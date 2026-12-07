// Package host is this package's side of the plugin line protocol
// (PLUGINS.md §4): one request line in, one answer line out, and the host's
// closed services in between. A resident runtime keeps the streams for its
// whole life; the per-request budgets reset at each request line.
package host

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// maxCalls mirrors the host's ordinary per-invocation ceiling. Asset reads
// have their own allowance, so a capture may page through the image without
// spending this budget.
const maxCalls = 16

// maxAssetCalls mirrors the host's asset.read allowance for one invocation.
const maxAssetCalls = 4096

// Client is one resident process's conversation with the host. Calls are
// serial: the protocol never has two host calls in flight.
type Client struct {
	input  *bufio.Reader
	output *bufio.Writer
	calls  int
	assets int
}

// NewClient wraps the process's streams.
func NewClient(input io.Reader, output io.Writer) *Client {
	return &Client{
		input:  bufio.NewReaderSize(input, 1<<20),
		output: bufio.NewWriterSize(output, 1<<20),
	}
}

// Reset starts a new request: both budgets are per invocation.
func (c *Client) Reset() {
	c.calls = 0
	c.assets = 0
}

// ReadRequestLine reads the next request line. io.EOF with no bytes means the
// host closed the stream and the process should exit.
func (c *Client) ReadRequestLine() ([]byte, error) {
	line, err := c.input.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return nil, io.EOF
	}
	return line, nil
}

// WriteLine writes one line and flushes it.
func (c *Client) WriteLine(line []byte) error {
	if _, err := c.output.Write(append(line, '\n')); err != nil {
		return errors.New("无法写入宿主响应")
	}
	return c.output.Flush()
}

type hostCall struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Service string `json:"service"`
	Method  string `json:"method,omitempty"`
	Params  any    `json:"params,omitempty"`
}

type hostCallResult struct {
	Type   string          `json:"type"`
	ID     string          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// call performs one host call and returns its raw result.
func (c *Client) call(
	ctx context.Context, service, method string, params any, asset bool,
) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, errors.New("调用已超时")
	}
	id := ""
	if asset {
		if c.assets >= maxAssetCalls {
			return nil, fmt.Errorf("一次调用最多读取资产 %d 次", maxAssetCalls)
		}
		c.assets++
		id = "a" + strconv.Itoa(c.assets)
	} else {
		if c.calls >= maxCalls {
			return nil, fmt.Errorf("一次调用最多请求宿主 %d 次", maxCalls)
		}
		c.calls++
		id = "t" + strconv.Itoa(c.calls)
	}
	line, err := json.Marshal(hostCall{
		Type:    "hostCall",
		ID:      id,
		Service: service,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, errors.New("无法编码宿主调用")
	}
	if err := c.WriteLine(line); err != nil {
		return nil, err
	}
	answer, err := c.input.ReadBytes('\n')
	if err != nil && len(answer) == 0 {
		return nil, errors.New("宿主没有回答调用")
	}
	var result hostCallResult
	if err := json.Unmarshal(answer, &result); err != nil {
		return nil, errors.New("无法解析宿主回答")
	}
	if result.Type != "hostCallResult" || result.ID != id {
		return nil, errors.New("宿主回答了意外的消息")
	}
	if !result.OK {
		if result.Error == "" {
			result.Error = "宿主拒绝了这次调用"
		}
		return nil, errors.New(result.Error)
	}
	return result.Result, nil
}

// ScreenCapture is one capture answer (D-1320).
type ScreenCapture struct {
	Cancelled bool  `json:"cancelled"`
	EntryID   int64 `json:"entryId"`
	Width     int   `json:"width"`
	Height    int   `json:"height"`
	Bytes     int64 `json:"bytes"`
}

// CaptureScreen asks the host to take one screenshot and store it as an image
// entry.
func (c *Client) CaptureScreen(ctx context.Context, fullScreen bool) (ScreenCapture, error) {
	raw, err := c.call(ctx, "screen.capture", "capture",
		map[string]any{"fullScreen": fullScreen}, false)
	if err != nil {
		return ScreenCapture{}, err
	}
	var capture ScreenCapture
	if err := json.Unmarshal(raw, &capture); err != nil {
		return ScreenCapture{}, errors.New("无法解析截图结果")
	}
	return capture, nil
}

// Recognition is the host's on-device OCR answer.
type Recognition struct {
	Text  string `json:"text"`
	Lines int    `json:"lines"`
}

// Recognize runs the host recognizer over one image entry.
func (c *Client) Recognize(ctx context.Context, entryID int64) (Recognition, error) {
	raw, err := c.call(ctx, "ocr.read", "recognize",
		map[string]any{"entryId": entryID}, false)
	if err != nil {
		return Recognition{}, err
	}
	var recognition Recognition
	if err := json.Unmarshal(raw, &recognition); err != nil {
		return Recognition{}, errors.New("无法解析识别结果")
	}
	return recognition, nil
}

// AssetInfo is one entry's payload metadata.
type AssetInfo struct {
	Kind  string `json:"kind"`
	MIME  string `json:"mime"`
	Bytes int64  `json:"bytes"`
}

type assetChunk struct {
	Data   string `json:"data"`
	Offset int64  `json:"offset"`
	Bytes  int    `json:"bytes"`
	EOF    bool   `json:"eof"`
}

// AssetInfo reads one entry's kind, MIME type and size without its bytes.
func (c *Client) AssetInfo(ctx context.Context, entryID int64) (AssetInfo, error) {
	raw, err := c.call(ctx, "asset.read", "info",
		map[string]any{"entryId": entryID}, true)
	if err != nil {
		return AssetInfo{}, err
	}
	var info AssetInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return AssetInfo{}, errors.New("无法解析资产信息")
	}
	return info, nil
}

// ReadAsset pages through one entry's bytes. The caller owns the size ceiling;
// this method only enforces the host's per-chunk bound.
func (c *Client) ReadAsset(
	ctx context.Context, entryID, offset, length int64,
) (data []byte, eof bool, total int64, err error) {
	if length < 1 || length > 1<<20 {
		return nil, false, 0, errors.New("资产分块长度无效")
	}
	raw, err := c.call(ctx, "asset.read", "read", map[string]any{
		"entryId": entryID,
		"offset":  offset,
		"length":  length,
	}, true)
	if err != nil {
		return nil, false, 0, err
	}
	var chunk assetChunk
	if err := json.Unmarshal(raw, &chunk); err != nil {
		return nil, false, 0, errors.New("无法解析资产分块")
	}
	data, err = base64.StdEncoding.DecodeString(chunk.Data)
	if err != nil {
		return nil, false, 0, errors.New("资产分块不是有效的 base64")
	}
	return data, chunk.EOF, chunk.Offset + int64(chunk.Bytes), nil
}

// NetworkRequest is one host-proxied HTTPS request. The host owns the socket,
// the destination check against the manifest's hosts, and the bounds.
type NetworkRequest struct {
	URL     string            `json:"url"`
	Method  string            `json:"method,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
}

// NetworkResponse is the bounded answer the proxy hands back.
type NetworkResponse struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

// Network performs one HTTPS request to a declared host.
func (c *Client) Network(
	ctx context.Context, request NetworkRequest,
) (NetworkResponse, error) {
	raw, err := c.call(ctx, "network.outbound", "", request, false)
	if err != nil {
		return NetworkResponse{}, err
	}
	var response NetworkResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return NetworkResponse{}, errors.New("无法解析网络回答")
	}
	return response, nil
}
