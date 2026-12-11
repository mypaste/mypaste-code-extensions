// Package host is this package's side of the plugin line protocol
// (PLUGINS.md section 4): one request line in, one answer line out, and the
// host's closed services in between. The runtime runs in command mode, so one
// process handles one page request; the call budget is still enforced because
// the host enforces it too.
package host

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/mypaste/com.mypaste.image-edit/src/internal/detect"
)

// maxCalls mirrors the host's ordinary per-invocation ceiling.
const maxCalls = 16

// Client is one request's conversation with the host. Calls are serial: the
// protocol never has two host calls in flight.
type Client struct {
	input  *bufio.Reader
	output *bufio.Writer
	calls  int
}

// NewClient wraps the process's streams.
func NewClient(input io.Reader, output io.Writer) *Client {
	return &Client{
		input:  bufio.NewReaderSize(input, 1<<20),
		output: bufio.NewWriterSize(output, 1<<20),
	}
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

func (c *Client) call(
	ctx context.Context, service, method string, params any,
) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, errors.New("调用已超时")
	}
	if c.calls >= maxCalls {
		return nil, fmt.Errorf("一次调用最多请求宿主 %d 次", maxCalls)
	}
	c.calls++
	id := "t" + strconv.Itoa(c.calls)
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
	if err := c.writeLine(line); err != nil {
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

func (c *Client) writeLine(line []byte) error {
	if _, err := c.output.Write(append(line, '\n')); err != nil {
		return errors.New("无法写入宿主响应")
	}
	return c.output.Flush()
}

// Region is a normalized rectangle in the original, unrotated image.
type Region struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Recognition is the text of one `recognize` answer.
type Recognition struct {
	Text  string `json:"text"`
	Lines int    `json:"lines"`
}

type recognizeParams struct {
	EntryID int64   `json:"entryId"`
	Region  *Region `json:"region,omitempty"`
}

type boxesParams struct {
	EntryID int64 `json:"entryId"`
}

type boxesAnswer struct {
	Lines []detect.Line `json:"lines"`
}

// Recognize runs the host recognizer over one image entry, optionally bounded
// to a normalized region of the original image.
func (c *Client) Recognize(
	ctx context.Context, entryID int64, region *Region,
) (Recognition, error) {
	raw, err := c.call(ctx, "ocr.read", "recognize",
		recognizeParams{EntryID: entryID, Region: region})
	if err != nil {
		return Recognition{}, err
	}
	var answer Recognition
	if err := json.Unmarshal(raw, &answer); err != nil {
		return Recognition{}, errors.New("无法解析识别结果")
	}
	return answer, nil
}

// RecognizeBoxes asks for every line and span with its normalized box. The
// host method takes the entry id only; a region is not part of its contract.
func (c *Client) RecognizeBoxes(
	ctx context.Context, entryID int64,
) ([]detect.Line, error) {
	raw, err := c.call(ctx, "ocr.read", "recognizeBoxes",
		boxesParams{EntryID: entryID})
	if err != nil {
		return nil, err
	}
	var answer boxesAnswer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return nil, errors.New("无法解析识别框结果")
	}
	return answer.Lines, nil
}

// CopyText writes plain text through the host's clipboard service, which also
// records it in the clipboard history.
func (c *Client) CopyText(ctx context.Context, text string) error {
	_, err := c.call(ctx, "clipboard.write", "write", map[string]string{"text": text})
	return err
}
