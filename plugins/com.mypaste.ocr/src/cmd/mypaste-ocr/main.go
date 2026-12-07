// Command mypaste-ocr is the screenshot text-and-colour extension's runtime.
//
// It is a resident process: the host starts it when the package is enabled and
// sends one request line per page action. The runtime keeps the last capture
// as a small nearest-neighbour grid, so moving the pointer answers an exact
// colour without re-reading the image for every move; a restart is invisible
// because every sampling request names the entry it works on and the runtime
// re-reads it when its cache is empty.
//
// Screen capture, OCR and asset bytes come from the host's closed services
// (D-1320). Translation is the only thing that leaves the machine, through the
// host's network proxy to the one declared host.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mypaste/com.mypaste.ocr/src/internal/host"
	"github.com/mypaste/com.mypaste.ocr/src/internal/pick"
	"github.com/mypaste/com.mypaste.ocr/src/internal/translate"
)

// Version is the extension version written into archive manifests. It must
// equal the manifest's version.
const Version = "1.0.0"

const (
	commandID = "ocr.request"
	// maxAssetBytes mirrors the host's image write bound.
	maxAssetBytes = 24 << 20
	// assetChunk is the host's largest asset.read chunk.
	assetChunk = 1 << 20
	// recognizeTimeout bounds the host's Vision pass for one request.
	recognizeTimeout = 2 * time.Minute
)

// invocation is the plugin request line, reduced to the fields this runtime
// reads. Unknown fields are ignored by design.
type invocation struct {
	ID             string `json:"id"`
	CommandID      string `json:"commandId"`
	DeadlineUnixMs int64  `json:"deadlineUnixMs"`
	Input          *struct {
		Text string `json:"text"`
	} `json:"input"`
}

type payload struct {
	Action     string  `json:"action"`
	EntryID    int64   `json:"entryId,omitempty"`
	FullScreen bool    `json:"fullScreen,omitempty"`
	X          float64 `json:"x,omitempty"`
	Y          float64 `json:"y,omitempty"`
	Text       string  `json:"text,omitempty"`
}

type failure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type result struct {
	Output string `json:"output,omitempty"`
}

type response struct {
	ID     string   `json:"id"`
	OK     bool     `json:"ok"`
	Result *result  `json:"result,omitempty"`
	Error  *failure `json:"error,omitempty"`
}

// answer is the page-facing result of one request. Its own ok and code let the
// page tell a refusal ("没有识别到文字" or a failed host service) from a host
// failure without reading the protocol envelope; the fields not used by one
// action are omitted.
type answer struct {
	OK    bool   `json:"ok"`
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`

	Cancelled     bool   `json:"cancelled,omitempty"`
	EntryID       int64  `json:"entryId,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	Preview       string `json:"preview,omitempty"`
	PreviewWidth  int    `json:"previewWidth,omitempty"`
	PreviewHeight int    `json:"previewHeight,omitempty"`

	Text  string   `json:"text,omitempty"`
	Lines []string `json:"lines,omitempty"`
	Empty bool     `json:"empty,omitempty"`

	X      int      `json:"x,omitempty"`
	Y      int      `json:"y,omitempty"`
	Hex    string   `json:"hex,omitempty"`
	RGB    string   `json:"rgb,omitempty"`
	HSL    string   `json:"hsl,omitempty"`
	R      uint8    `json:"r,omitempty"`
	G      uint8    `json:"g,omitempty"`
	B      uint8    `json:"b,omitempty"`
	H      int      `json:"h,omitempty"`
	S      int      `json:"s,omitempty"`
	L      int      `json:"l,omitempty"`
	Radius int      `json:"radius,omitempty"`
	Cells  []string `json:"cells,omitempty"`

	Source      string `json:"source,omitempty"`
	Target      string `json:"target,omitempty"`
	Translation string `json:"translation,omitempty"`
}

// refused answers one action that could not run, with a stable code the page
// may branch on.
func refused(code, message string) answer {
	return answer{Code: code, Error: message}
}

type runner struct {
	client *host.Client
	grid   *pick.Grid
}

func main() {
	run(os.Stdin, os.Stdout)
}

// run is the resident loop: read one request, answer one line, repeat until
// the host closes stdin.
func run(input io.Reader, output io.Writer) {
	client := host.NewClient(input, output)
	r := &runner{client: client}
	for {
		line, err := client.ReadRequestLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
			return
		}
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		client.Reset()
		answer := r.handleLine(line)
		if err := client.WriteLine(answer); err != nil {
			return
		}
	}
}

func (r *runner) handleLine(line []byte) []byte {
	var inv invocation
	if err := json.Unmarshal(line, &inv); err != nil {
		return encodeResponse(response{OK: false,
			Error: &failure{Code: "bad-request", Message: "无法解析调用请求"}})
	}
	ctx := context.Background()
	if inv.DeadlineUnixMs > 0 {
		deadline := time.UnixMilli(inv.DeadlineUnixMs)
		if remaining := time.Until(deadline); remaining > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, remaining)
			defer cancel()
		}
	}
	output := r.handle(ctx, inv)
	encoded, err := json.Marshal(output)
	if err != nil {
		return encodeResponse(response{ID: inv.ID, OK: false,
			Error: &failure{Code: "encode-failed", Message: "无法编码结果"}})
	}
	return encodeResponse(response{ID: inv.ID, OK: true,
		Result: &result{Output: string(encoded)}})
}

func encodeResponse(answer response) []byte {
	encoded, err := json.Marshal(answer)
	if err != nil {
		encoded, _ = json.Marshal(response{
			ID: answer.ID, OK: false,
			Error: &failure{Code: "encode-failed", Message: "无法编码结果"},
		})
	}
	return encoded
}

func (r *runner) handle(ctx context.Context, inv invocation) answer {
	if inv.CommandID != "" && inv.CommandID != commandID {
		return refused("unknown-command", "未知的取字取色命令")
	}
	if inv.Input == nil || strings.TrimSpace(inv.Input.Text) == "" {
		return refused("bad-request", "缺少操作参数")
	}
	var request payload
	decoder := json.NewDecoder(strings.NewReader(inv.Input.Text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return refused("bad-request", "操作参数无效")
	}
	switch request.Action {
	case "capture":
		return r.capture(ctx, request)
	case "recognize":
		return r.recognize(ctx, request)
	case "attach":
		return r.attach(ctx, request)
	case "sample":
		return r.sample(ctx, request)
	case "translate":
		return r.translate(ctx, request)
	default:
		return refused("bad-request", "未知的操作")
	}
}

func (r *runner) capture(ctx context.Context, request payload) answer {
	capture, err := r.client.CaptureScreen(ctx, request.FullScreen)
	if err != nil {
		return refused("capture-failed", err.Error())
	}
	if capture.Cancelled {
		return answer{OK: true, Cancelled: true}
	}
	grid, err := r.loadGrid(ctx, capture.EntryID)
	if err != nil {
		return refused("capture-failed", err.Error())
	}
	return captureView(grid)
}

func (r *runner) attach(ctx context.Context, request payload) answer {
	if request.EntryID <= 0 {
		return refused("bad-request", "缺少图片条目编号")
	}
	grid, err := r.loadGrid(ctx, request.EntryID)
	if err != nil {
		return refused("attach-failed", err.Error())
	}
	return captureView(grid)
}

func (r *runner) recognize(ctx context.Context, request payload) answer {
	if request.EntryID <= 0 {
		return refused("bad-request", "缺少图片条目编号")
	}
	recognizeCtx, cancel := context.WithTimeout(ctx, recognizeTimeout)
	defer cancel()
	recognition, err := r.client.Recognize(recognizeCtx, request.EntryID)
	if err != nil {
		return refused("recognize-failed", err.Error())
	}
	lines := splitLines(recognition.Text)
	return answer{
		OK:    true,
		Text:  strings.Join(lines, "\n"),
		Lines: lines,
		Empty: len(lines) == 0,
	}
}

func (r *runner) sample(ctx context.Context, request payload) answer {
	if request.EntryID <= 0 {
		return refused("bad-request", "缺少图片条目编号")
	}
	grid, err := r.loadGrid(ctx, request.EntryID)
	if err != nil {
		return refused("sample-failed", err.Error())
	}
	sample := grid.Sample(request.X, request.Y)
	return answer{
		OK:      true,
		EntryID: grid.EntryID,
		X:       sample.X,
		Y:       sample.Y,
		Width:   grid.Width,
		Height:  grid.Height,
		Hex:     sample.Color.Hex(),
		RGB:     sample.Color.RGB(),
		HSL:     sample.Color.HSL(),
		R:       sample.Color.R,
		G:       sample.Color.G,
		B:       sample.Color.B,
		H:       sample.Color.H,
		S:       sample.Color.S,
		L:       sample.Color.L,
		Radius:  sample.Radius,
		Cells:   sample.Cells,
	}
}

func (r *runner) translate(ctx context.Context, request payload) answer {
	translated, err := translate.Translate(ctx, r.client, request.Text)
	if err != nil {
		return refused("translate-failed", err.Error())
	}
	return answer{
		OK:          true,
		Source:      translated.Source,
		Target:      translated.Target,
		Translation: translated.Translation,
	}
}

// loadGrid returns the cached grid for one entry, re-reading the image when
// the resident process has restarted or a different capture is named.
func (r *runner) loadGrid(ctx context.Context, entryID int64) (*pick.Grid, error) {
	if r.grid != nil && r.grid.EntryID == entryID {
		return r.grid, nil
	}
	data, err := r.readAsset(ctx, entryID)
	if err != nil {
		return nil, err
	}
	grid, err := pick.New(entryID, data)
	if err != nil {
		return nil, err
	}
	r.grid = grid
	return grid, nil
}

func (r *runner) readAsset(ctx context.Context, entryID int64) ([]byte, error) {
	info, err := r.client.AssetInfo(ctx, entryID)
	if err != nil {
		return nil, err
	}
	if info.Kind != "image" {
		return nil, errors.New("只能读取图片条目")
	}
	if info.MIME != "image/png" && info.MIME != "image/jpeg" {
		return nil, errors.New("图片格式不受支持")
	}
	if info.Bytes <= 0 || info.Bytes > maxAssetBytes {
		return nil, errors.New("图片大小超出取色上限")
	}
	data := make([]byte, 0, info.Bytes)
	var offset int64
	for offset < info.Bytes {
		length := int64(assetChunk)
		if remaining := info.Bytes - offset; remaining < length {
			length = remaining
		}
		chunk, eof, _, err := r.client.ReadAsset(ctx, entryID, offset, length)
		if err != nil {
			return nil, err
		}
		if len(chunk) == 0 {
			return nil, errors.New("图片读取提前结束")
		}
		data = append(data, chunk...)
		offset += int64(len(chunk))
		if eof {
			break
		}
	}
	return data, nil
}

func captureView(grid *pick.Grid) answer {
	return answer{
		OK:            true,
		EntryID:       grid.EntryID,
		Width:         grid.SourceWidth,
		Height:        grid.SourceHeight,
		Preview:       grid.Preview,
		PreviewWidth:  grid.Width,
		PreviewHeight: grid.Height,
	}
}

// splitLines turns recognized text into display rows: edge whitespace goes,
// empty rows disappear, and the order is the recognizer's.
func splitLines(text string) []string {
	lines := make([]string, 0, strings.Count(text, "\n")+1)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}
