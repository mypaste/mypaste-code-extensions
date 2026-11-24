// Command mypaste-extract is the content-parse extension's own runtime.
//
// Protocol v3 lets a UI package declare a runtime and placement-less internal
// commands (D-1084); only this package's pages can reach them, and they never
// appear in the command palette. The rules live in internal/extract, so the
// settings tab, the dock's preview surface and the card action all run the
// same scan:
//
//   - extract.scan       the page hands over its text and its templates and
//     gets back every match, its groups and the rule labels
//   - extract.templates  reads or replaces the reader's custom templates in
//     the package's private storage
//   - extract.keyinfo    the card action: scans the entity with the stored
//     templates and answers with the copy effect
//
// The runtime speaks the plugin v2 line protocol (PLUGINS.md §4): one request
// line on stdin, one response line on stdout, host calls in between.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.extract/src/internal/extract"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.extract/src/internal/host"
)

const (
	// The host bounds extension text at 256 KiB; this is a second, looser
	// ceiling so a broken caller cannot make the runtime buffer forever.
	maxRequestBytes = 1 << 20
	storageKey      = "templates.json"
	errorCode       = "extract-failed"
)

// invocation is the plugin v2 request line, reduced to the fields these
// commands read. Unknown fields are ignored by design.
type invocation struct {
	ID             string `json:"id"`
	Method         string `json:"method"`
	CommandID      string `json:"commandId"`
	DeadlineUnixMs int64  `json:"deadlineUnixMs"`
	Input          *struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"input"`
	Selection *struct {
		Text string `json:"text"`
	} `json:"selection"`
}

func (call invocation) text() string {
	if call.Selection != nil && call.Selection.Text != "" {
		return call.Selection.Text
	}
	if call.Input != nil {
		return call.Input.Text
	}
	return ""
}

// response is the one-line reply. Exactly one of result / error is set.
type response struct {
	ID     string       `json:"id"`
	OK     bool         `json:"ok"`
	Result *resultShape `json:"result,omitempty"`
	Error  *errorShape  `json:"error,omitempty"`
}

type resultShape struct {
	Output string `json:"output"`
	Effect string `json:"effect,omitempty"`
}

type errorShape struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// scanRequest is the page's payload for extract.scan.
type scanRequest struct {
	Text      string             `json:"text"`
	Templates []extract.Template `json:"templates"`
}

// templatesRequest is the page's payload for extract.templates.
type templatesRequest struct {
	Op        string             `json:"op"`
	Templates []extract.Template `json:"templates"`
}

// templatesAnswer is what read and save both answer with.
type templatesAnswer struct {
	Version   int                `json:"version"`
	Templates []extract.Template `json:"templates"`
}

func main() {
	run(os.Stdin, os.Stdout)
}

// run is one invocation, separated from main so the protocol can be tested
// in process against a stand-in host.
func run(input io.Reader, output io.Writer) {
	client := host.NewClient(input, output)
	request, err := client.ReadRequestLine()
	if err != nil {
		respond(client, failure("", err.Error()))
		return
	}
	if len(request) > maxRequestBytes {
		respond(client, failure("", "请求过大"))
		return
	}
	var call invocation
	if err := json.Unmarshal(request, &call); err != nil {
		respond(client, failure("", "请求不是有效的 JSON"))
		return
	}
	if call.ID == "" {
		// The host matches responses by ID; an unnamed request cannot be
		// answered usefully.
		respond(client, failure("", "调用请求缺少请求 ID"))
		return
	}
	if call.DeadlineUnixMs > 0 && time.Now().UnixMilli() >= call.DeadlineUnixMs {
		respond(client, failure(call.ID, "调用已超时"))
		return
	}
	ctx := context.Background()
	if call.DeadlineUnixMs > 0 {
		deadline := time.UnixMilli(call.DeadlineUnixMs)
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	text := call.text()
	switch call.CommandID {
	case "extract.scan":
		handleScan(client, call.ID, text)
	case "extract.templates":
		handleTemplates(ctx, client, call.ID, text)
	case "extract.keyinfo":
		handleKeyInfo(ctx, client, call.ID, text)
	default:
		respond(client, failure(call.ID, "不支持的操作"))
	}
}

// handleScan answers one scan. Empty text is a legitimate question — the page
// asks it to learn the rule set before anything is pasted — and an invalid
// template does not fail the scan: the engine compiles only the fields it can,
// and the page shows what it gets.
func handleScan(client *host.Client, id, text string) {
	var request scanRequest
	if err := json.Unmarshal([]byte(text), &request); err != nil {
		respond(client, failure(id, "无法读取扫描请求"))
		return
	}
	result := extract.Scan(request.Text, request.Templates)
	answer, err := json.Marshal(result)
	if err != nil {
		respond(client, failure(id, "无法编码识别结果"))
		return
	}
	respond(client, success(id, string(answer)))
}

// handleTemplates reads or replaces the reader's custom templates. The stored
// file is the one owner of them; a save validates the whole list first, so a
// broken pattern never reaches storage.
func handleTemplates(ctx context.Context, client *host.Client, id, text string) {
	var request templatesRequest
	if err := json.Unmarshal([]byte(text), &request); err != nil {
		respond(client, failure(id, "无法读取模板请求"))
		return
	}
	switch request.Op {
	case "read":
		templates, err := readTemplates(ctx, client)
		if err != nil {
			respond(client, failure(id, err.Error()))
			return
		}
		answer, err := json.Marshal(templatesAnswer{Version: 1, Templates: templates})
		if err != nil {
			respond(client, failure(id, "无法编码模板"))
			return
		}
		respond(client, success(id, string(answer)))
	case "save":
		templates, err := extract.ValidateTemplates(request.Templates)
		if err != nil {
			respond(client, failure(id, err.Error()))
			return
		}
		payload, err := json.Marshal(templatesAnswer{Version: 1, Templates: templates})
		if err != nil {
			respond(client, failure(id, "无法编码模板"))
			return
		}
		if err := client.StorageWrite(ctx, storageKey, payload); err != nil {
			respond(client, failure(id, "无法保存模板："+err.Error()))
			return
		}
		respond(client, success(id, string(payload)))
	default:
		respond(client, failure(id, "未知的模板操作"))
	}
}

// handleKeyInfo is the card action: it scans the entity with the stored
// templates and asks the host to copy the summary it produced.
func handleKeyInfo(ctx context.Context, client *host.Client, id, text string) {
	if strings.TrimSpace(text) == "" {
		respond(client, failure(id, "这条条目没有可解析的文字"))
		return
	}
	templates, err := readTemplates(ctx, client)
	if err != nil {
		respond(client, failure(id, err.Error()))
		return
	}
	result := extract.Scan(text, templates)
	summary := extract.Summary(result)
	if summary == "" {
		respond(client, failure(id, "没有识别到可提取的信息"))
		return
	}
	answer := response{
		ID:     id,
		OK:     true,
		Result: &resultShape{Output: summary, Effect: "copy"},
	}
	write(client, answer)
}

func readTemplates(ctx context.Context, client *host.Client) ([]extract.Template, error) {
	raw, err := client.StorageRead(ctx, storageKey)
	if err != nil {
		if errors.Is(err, host.ErrMissingKey) || err.Error() == host.ErrMissingKey.Error() {
			// The answer carries a list, never null: a reader who has saved
			// nothing yet still gets `"templates":[]`.
			return []extract.Template{}, nil
		}
		return nil, errors.New("无法读取模板：" + err.Error())
	}
	var stored templatesAnswer
	if err := json.Unmarshal(raw, &stored); err != nil {
		return nil, errors.New("模板文件无法解析")
	}
	validated, err := extract.ValidateTemplates(stored.Templates)
	if err != nil {
		return nil, errors.New("模板文件无效：" + err.Error())
	}
	return validated, nil
}

func success(id, output string) response {
	return response{ID: id, OK: true, Result: &resultShape{Output: output}}
}

func failure(id, message string) response {
	return response{ID: id, Error: &errorShape{Code: errorCode, Message: message}}
}

// write encodes one answer line, bounded so a runaway field cannot reach the
// host as a partial line.
func write(client *host.Client, answer response) {
	line, err := json.Marshal(answer)
	if err != nil {
		return
	}
	_ = client.WriteLine(line)
}

func respond(client *host.Client, answer response) {
	write(client, answer)
}
