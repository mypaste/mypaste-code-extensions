package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"testing"
	"time"
)

// requestAsset is a 3-pixel-wide PNG whose columns are three known colours.
func requestAsset(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 0x0a, A: 255})
	img.SetNRGBA(1, 0, color.NRGBA{G: 0x14, A: 255})
	img.SetNRGBA(2, 0, color.NRGBA{B: 0x1e, A: 255})
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// fakeHost answers the closed services for one runtime process.
type fakeHost struct {
	asset        []byte
	entryID      int64
	cancelled    bool
	ocrText      string
	translation  string
	assetInfos   int
	assetReads   int
	networkCalls int
	otherCalls   int
	failService  string
}

func (f *fakeHost) respond(service, method string, params json.RawMessage) (any, string) {
	if service == f.failService {
		return nil, "服务失败"
	}
	switch service {
	case "screen.capture":
		if f.cancelled {
			return map[string]any{"cancelled": true}, ""
		}
		return map[string]any{
			"cancelled": false,
			"entryId":   f.entryID,
			"width":     3,
			"height":    1,
			"bytes":     len(f.asset),
		}, ""
	case "ocr.read":
		return map[string]any{"text": f.ocrText}, ""
	case "asset.read":
		if method == "info" {
			f.assetInfos++
			return map[string]any{
				"kind": "image", "mime": "image/png", "bytes": len(f.asset),
			}, ""
		}
		f.assetReads++
		var read struct {
			Offset int64 `json:"offset"`
			Length int64 `json:"length"`
		}
		if err := json.Unmarshal(params, &read); err != nil {
			return nil, "参数无效"
		}
		end := read.Offset + read.Length
		if end > int64(len(f.asset)) {
			end = int64(len(f.asset))
		}
		chunk := f.asset[read.Offset:end]
		return map[string]any{
			"data":   base64.StdEncoding.EncodeToString(chunk),
			"offset": read.Offset,
			"bytes":  len(chunk),
			"eof":    end >= int64(len(f.asset)),
		}, ""
	case "network.outbound":
		f.networkCalls++
		return map[string]any{
			"status": 200,
			"body":   `{"sentences":[{"trans":"` + f.translation + `"}]}`,
		}, ""
	default:
		f.otherCalls++
		return nil, "未知服务"
	}
}

type harness struct {
	t           *testing.T
	toRuntime   *io.PipeWriter
	fromRuntime *bufio.Reader
	host        *fakeHost
}

func startHarness(t *testing.T, host *fakeHost) *harness {
	t.Helper()
	inReader, inWriter := io.Pipe()
	outReader, outWriter := io.Pipe()
	go run(inReader, outWriter)
	t.Cleanup(func() {
		_ = inWriter.Close()
		_ = outWriter.Close()
	})
	return &harness{
		t:           t,
		toRuntime:   inWriter,
		fromRuntime: bufio.NewReader(outReader),
		host:        host,
	}
}

func (h *harness) readLine() []byte {
	h.t.Helper()
	type readResult struct {
		line []byte
		err  error
	}
	done := make(chan readResult, 1)
	go func() {
		line, err := h.fromRuntime.ReadBytes('\n')
		done <- readResult{line: line, err: err}
	}()
	select {
	case result := <-done:
		if result.err != nil && len(result.line) == 0 {
			h.t.Fatalf("runtime closed its output: %v", result.err)
		}
		return result.line
	case <-time.After(5 * time.Second):
		h.t.Fatal("runtime did not answer in time")
		return nil
	}
}

// request sends one page action and answers its host calls until the runtime
// writes the response line.
func (h *harness) request(id string, payload map[string]any) response {
	h.t.Helper()
	text, err := json.Marshal(payload)
	if err != nil {
		h.t.Fatal(err)
	}
	line, err := json.Marshal(map[string]any{
		"id":        id,
		"commandId": commandID,
		"input":     map[string]any{"text": string(text)},
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.toRuntime.Write(append(line, '\n')); err != nil {
		h.t.Fatal(err)
	}
	for {
		answer := h.readLine()
		var event struct {
			Type    string          `json:"type"`
			ID      string          `json:"id"`
			Service string          `json:"service"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(answer, &event); err != nil {
			h.t.Fatalf("runtime wrote %q: %v", answer, err)
		}
		if event.Type != "hostCall" {
			var response response
			if err := json.Unmarshal(answer, &response); err != nil {
				h.t.Fatalf("response %q: %v", answer, err)
			}
			if response.ID != id {
				h.t.Fatalf("response id = %q, want %q", response.ID, id)
			}
			return response
		}
		result, failureMessage := h.host.respond(event.Service, event.Method, event.Params)
		reply := map[string]any{
			"type": "hostCallResult",
			"id":   event.ID,
			"ok":   failureMessage == "",
		}
		if failureMessage == "" {
			reply["result"] = result
		} else {
			reply["error"] = failureMessage
		}
		encoded, err := json.Marshal(reply)
		if err != nil {
			h.t.Fatal(err)
		}
		if _, err := h.toRuntime.Write(append(encoded, '\n')); err != nil {
			h.t.Fatal(err)
		}
	}
}

// decodeAnswer reads one page-facing answer. The protocol envelope must have
// succeeded; a refusal is reported inside the output.
func decodeAnswer(t *testing.T, envelope response) answer {
	t.Helper()
	if !envelope.OK || envelope.Result == nil {
		t.Fatalf("request failed: %#v", envelope.Error)
	}
	var value answer
	if err := json.Unmarshal([]byte(envelope.Result.Output), &value); err != nil {
		t.Fatalf("output %q: %v", envelope.Result.Output, err)
	}
	return value
}

// expectAnswer reads an answer the page expects to succeed.
func expectAnswer(t *testing.T, envelope response) answer {
	t.Helper()
	value := decodeAnswer(t, envelope)
	if !value.OK {
		t.Fatalf("answer refused: %s %s", value.Code, value.Error)
	}
	return value
}

func TestCaptureThenSampleReusesOneGrid(t *testing.T) {
	host := &fakeHost{asset: requestAsset(t), entryID: 7, ocrText: "第一行\n第二行",
		translation: "hello"}
	runtime := startHarness(t, host)

	capture := expectAnswer(t,
		runtime.request("r1", map[string]any{"action": "capture"}))
	if capture.Cancelled || capture.EntryID != 7 || capture.Width != 3 ||
		capture.Height != 1 || capture.PreviewWidth != 3 ||
		!strings.HasPrefix(capture.Preview, "data:image/jpeg;base64,") {
		t.Fatalf("capture = %#v", capture)
	}
	if host.assetInfos != 1 || host.assetReads != 1 {
		t.Fatalf("capture asset reads = %d/%d", host.assetInfos, host.assetReads)
	}

	sample := expectAnswer(t, runtime.request("r2", map[string]any{
		"action": "sample", "entryId": 7, "x": 0.5 / 3, "y": 0.5,
	}))
	if sample.Hex != "#0A0000" || sample.RGB != "rgb(10, 0, 0)" ||
		sample.HSL != "hsl(0, 100%, 2%)" {
		t.Fatalf("sample = %#v", sample)
	}
	if len(sample.Cells) != 121 || sample.Cells[60] != "#0A0000" {
		t.Fatalf("magnifier = %d cells", len(sample.Cells))
	}
	if host.assetInfos != 1 || host.assetReads != 1 {
		t.Fatalf("sample re-read the asset: %d/%d", host.assetInfos, host.assetReads)
	}

	recognize := expectAnswer(t, runtime.request("r3", map[string]any{
		"action": "recognize", "entryId": 7,
	}))
	if len(recognize.Lines) != 2 || recognize.Text != "第一行\n第二行" ||
		recognize.Empty {
		t.Fatalf("recognize = %#v", recognize)
	}

	translated := expectAnswer(t, runtime.request("r4", map[string]any{
		"action": "translate", "text": "第一行\n第二行",
	}))
	if translated.Translation != "hello" || translated.Source != "zh" ||
		translated.Target != "en" {
		t.Fatalf("translate = %#v", translated)
	}
}

func TestCancelledCaptureIsAnAnswer(t *testing.T) {
	host := &fakeHost{asset: requestAsset(t), entryID: 7, cancelled: true}
	runtime := startHarness(t, host)
	capture := expectAnswer(t,
		runtime.request("r1", map[string]any{"action": "capture", "fullScreen": true}))
	if !capture.Cancelled || capture.EntryID != 0 {
		t.Fatalf("cancelled capture = %#v", capture)
	}
}

func TestSampleAfterRestartReadsTheEntryItNames(t *testing.T) {
	host := &fakeHost{asset: requestAsset(t), entryID: 7}
	runtime := startHarness(t, host)
	sample := expectAnswer(t, runtime.request("r1", map[string]any{
		"action": "sample", "entryId": 7, "x": 0.9, "y": 0.5,
	}))
	if sample.Hex != "#00001E" || sample.X != 2 {
		t.Fatalf("sample = %#v", sample)
	}
	if host.assetInfos != 1 || host.assetReads != 1 {
		t.Fatalf("cache-miss sample reads = %d/%d", host.assetInfos, host.assetReads)
	}

	attach := expectAnswer(t, runtime.request("r2", map[string]any{
		"action": "attach", "entryId": 7,
	}))
	if attach.EntryID != 7 || attach.PreviewWidth != 3 {
		t.Fatalf("attach = %#v", attach)
	}
}

func TestRefusalsCarryCodes(t *testing.T) {
	host := &fakeHost{asset: requestAsset(t), entryID: 7, failService: "ocr.read"}
	runtime := startHarness(t, host)

	unknown := decodeAnswer(t, runtime.request("r1", map[string]any{"action": "nope"}))
	if unknown.OK || unknown.Code != "bad-request" {
		t.Fatalf("unknown action = %#v", unknown)
	}
	missing := decodeAnswer(t, runtime.request("r2", map[string]any{"action": "recognize"}))
	if missing.OK || missing.Code != "bad-request" {
		t.Fatalf("missing entry = %#v", missing)
	}
	failed := decodeAnswer(t, runtime.request("r3", map[string]any{
		"action": "recognize", "entryId": 7,
	}))
	if failed.OK || failed.Code != "recognize-failed" ||
		!strings.Contains(failed.Error, "服务失败") {
		t.Fatalf("failed recognition = %#v", failed)
	}
	strict := decodeAnswer(t, runtime.request("r4", map[string]any{
		"action": "sample", "entryId": 7, "surprise": 1,
	}))
	if strict.OK || strict.Code != "bad-request" {
		t.Fatalf("unknown field accepted = %#v", strict)
	}
}

func TestEmptyRecognitionIsAnAnswer(t *testing.T) {
	host := &fakeHost{asset: requestAsset(t), entryID: 7, ocrText: "\n \n"}
	runtime := startHarness(t, host)
	recognize := expectAnswer(t, runtime.request("r1", map[string]any{
		"action": "recognize", "entryId": 7,
	}))
	if !recognize.Empty || recognize.Text != "" || len(recognize.Lines) != 0 {
		t.Fatalf("empty recognition = %#v", recognize)
	}
}
