// Command mypaste-image-edit is the image editor surface's own runtime.
//
// Protocol v3 lets a UI package that declares `kind: "ui"` also declare a
// runtime and internal commands (no placement). Only this package's own
// surface can reach them, and they never appear in the command palette. The
// page uses the runtime for two jobs that need the host's closed services:
// recognizing text in a user-selected region, and finding the boxes of
// sensitive text for one-click redaction. Both happen on this machine; the
// runtime never sees an asset path or writes a log.
//
// The runtime speaks the plugin v2 line protocol (PLUGINS.md section 4): one
// request line on stdin, one response line on stdout. `mode: "command"` starts
// one process per page request, so this program handles exactly one.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mypaste/com.mypaste.image-edit/src/internal/host"
	"github.com/mypaste/com.mypaste.image-edit/src/internal/ops"
)

// Version is the extension version written into archive manifests. It must
// equal the manifest's version.
const Version = "3.5.0"

const (
	// The host bounds extension text at 256 KiB; this is a second, looser
	// ceiling so a broken caller cannot make the runtime buffer forever.
	maxRequestBytes = 1 << 20
	// recognizeTimeout bounds one host recognition pass, including the
	// page's declared long-running command.
	recognizeTimeout = 2 * time.Minute
)

// invocation is the plugin v2 request line, reduced to the fields this
// command reads. Unknown fields are ignored by design.
type invocation struct {
	ID        string `json:"id"`
	CommandID string `json:"commandId"`
	Selection *struct {
		Text string `json:"text"`
	} `json:"selection"`
	Input *struct {
		Text string `json:"text"`
	} `json:"input"`
	DeadlineUnixMs int64 `json:"deadlineUnixMs"`
}

// response is the one-line reply. Exactly one of result / error is set.
type response struct {
	ID     string       `json:"id"`
	OK     bool         `json:"ok"`
	Result *resultShape `json:"result,omitempty"`
	Error  *errorShape  `json:"error,omitempty"`
}

type resultShape struct {
	Output string `json:"output,omitempty"`
}

type errorShape struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func main() {
	raw, err := readRequest()
	if err != nil {
		respond(failure("", "读取请求失败"))
		return
	}
	var call invocation
	if err := json.Unmarshal(raw, &call); err != nil {
		respond(failure("", "请求不是有效的 JSON"))
		return
	}
	if call.ID == "" {
		// The host matches responses by ID; an unnamed request cannot be
		// answered usefully.
		respond(failure("", "调用请求缺少请求 ID"))
		return
	}
	if call.DeadlineUnixMs > 0 && time.Now().UnixMilli() >= call.DeadlineUnixMs {
		respond(failure(call.ID, "调用已超时"))
		return
	}
	if call.CommandID != ops.CommandID {
		respond(failure(call.ID, "不支持的内部命令"))
		return
	}
	payload := call.text()
	if strings.TrimSpace(payload) == "" {
		respond(failure(call.ID, "请求缺少参数"))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), recognizeTimeout)
	defer cancel()
	answer, err := ops.Handle(ctx, host.NewClient(os.Stdin, os.Stdout), []byte(payload))
	if err != nil {
		if typed, ok := err.(*ops.Error); ok {
			respond(failure(call.ID, typed.Message))
			return
		}
		respond(failure(call.ID, "图片识别失败"))
		return
	}
	encoded, err := json.Marshal(answer)
	if err != nil {
		respond(failure(call.ID, "无法编码结果"))
		return
	}
	respond(response{ID: call.ID, OK: true, Result: &resultShape{Output: string(encoded)}})
}

func (call invocation) text() string {
	if call.Input != nil && call.Input.Text != "" {
		return call.Input.Text
	}
	if call.Selection != nil {
		return call.Selection.Text
	}
	return ""
}

func respond(answer response) {
	encoded, err := json.Marshal(answer)
	if err != nil {
		return
	}
	os.Stdout.Write(append(encoded, '\n'))
}

func failure(id, message string) response {
	return response{ID: id, Error: &errorShape{Code: "image-edit-failed", Message: message}}
}

func readRequest() ([]byte, error) {
	reader := bufio.NewReaderSize(os.Stdin, 64*1024)
	var buffer bytes.Buffer
	for {
		chunk, err := reader.ReadSlice('\n')
		if buffer.Len()+len(chunk) > maxRequestBytes {
			return nil, errors.New("请求过大")
		}
		buffer.Write(chunk)
		if err == nil {
			return buffer.Bytes(), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			if buffer.Len() > 0 {
				return buffer.Bytes(), nil
			}
			return nil, errors.New("请求为空")
		}
		return nil, errors.New("读取请求失败")
	}
}
