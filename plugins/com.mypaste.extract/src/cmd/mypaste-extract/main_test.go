package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// storageStub is the package's private directory as the host would keep it.
type storageStub map[string][]byte

type hostCallLine struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Service string `json:"service"`
	Method  string `json:"method"`
	Params  struct {
		Key  string `json:"key"`
		Data string `json:"data"`
	} `json:"params"`
}

// invoke runs one request through the real protocol: the runtime talks to a
// stand-in host over two pipes, exactly as it does to MyPaste.
func invoke(t *testing.T, request string, storage storageStub) response {
	t.Helper()
	runtimeIn, toRuntime := io.Pipe()
	fromRuntime, runtimeOut := io.Pipe()
	defer toRuntime.Close()
	defer fromRuntime.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		run(runtimeIn, runtimeOut)
		_ = runtimeOut.Close()
	}()
	hostIn := bufio.NewWriter(toRuntime)
	if _, err := hostIn.WriteString(request + "\n"); err != nil {
		t.Fatalf("write request: %v", err)
	}
	if err := hostIn.Flush(); err != nil {
		t.Fatalf("flush request: %v", err)
	}
	reader := bufio.NewReader(fromRuntime)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil && len(line) == 0 {
			t.Fatalf("runtime closed without an answer: %v", err)
		}
		var envelope struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &envelope); err != nil {
			t.Fatalf("runtime wrote an unreadable line: %v", err)
		}
		if envelope.Type == "hostCall" {
			var call hostCallLine
			if err := json.Unmarshal(line, &call); err != nil {
				t.Fatalf("bad host call: %v", err)
			}
			answer := map[string]any{"type": "hostCallResult", "id": call.ID, "ok": true}
			switch {
			case call.Service != "storage.plugin":
				answer["ok"] = false
				answer["error"] = "未知服务"
			case call.Method == "read":
				data, ok := storage[call.Params.Key]
				if !ok {
					answer["ok"] = false
					answer["error"] = "存储项不存在"
				} else {
					answer["result"] = map[string]string{
						"data": base64.StdEncoding.EncodeToString(data),
					}
				}
			case call.Method == "write":
				data, err := base64.StdEncoding.DecodeString(call.Params.Data)
				if err != nil {
					answer["ok"] = false
					answer["error"] = "坏数据"
				} else {
					storage[call.Params.Key] = data
				}
			default:
				answer["ok"] = false
				answer["error"] = "未知方法"
			}
			payload, err := json.Marshal(answer)
			if err != nil {
				t.Fatalf("encode answer: %v", err)
			}
			if _, err := hostIn.WriteString(string(payload) + "\n"); err != nil {
				t.Fatalf("write answer: %v", err)
			}
			if err := hostIn.Flush(); err != nil {
				t.Fatalf("flush answer: %v", err)
			}
			continue
		}
		var answer response
		if err := json.Unmarshal(line, &answer); err != nil {
			t.Fatalf("bad response: %v (%s)", err, line)
		}
		return answer
	}
}

func request(t *testing.T, commandID, text string) string {
	t.Helper()
	line, err := json.Marshal(map[string]any{
		"id":        "req-1",
		"method":    "invoke",
		"commandId": commandID,
		"input":     map[string]string{"type": "text", "text": text},
	})
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	return string(line)
}

var samplePhone = strings.Join([]string{"1", "3", "8", "0013", "8000"}, "")

func TestScanReturnsMatchesAndGroups(t *testing.T) {
	payload, _ := json.Marshal(map[string]any{
		"text": "电话 " + samplePhone,
	})
	answer := invoke(t, request(t, "extract.scan", string(payload)), storageStub{})
	if !answer.OK {
		t.Fatalf("scan failed: %+v", answer.Error)
	}
	if !strings.Contains(answer.Result.Output, `"ruleId":"mobile"`) {
		t.Fatalf("scan output = %s", answer.Result.Output)
	}
	if !strings.Contains(answer.Result.Output, `"groups"`) {
		t.Fatalf("scan output has no groups: %s", answer.Result.Output)
	}
}

func TestScanWithoutTextStillNamesTheRules(t *testing.T) {
	// The page asks this before anything is pasted, so it can draw its chips.
	payload, _ := json.Marshal(map[string]string{"text": ""})
	answer := invoke(t, request(t, "extract.scan", string(payload)), storageStub{})
	if !answer.OK {
		t.Fatalf("empty scan failed: %+v", answer.Error)
	}
	if !strings.Contains(answer.Result.Output, `"id":"mobile"`) ||
		!strings.Contains(answer.Result.Output, `"matches":[]`) {
		t.Fatalf("empty scan output = %s", answer.Result.Output)
	}
}

func TestReadingTemplatesBeforeAnySaveAnswersAnEmptyList(t *testing.T) {
	read, _ := json.Marshal(map[string]string{"op": "read"})
	answer := invoke(t, request(t, "extract.templates", string(read)), storageStub{})
	if !answer.OK {
		t.Fatalf("read failed: %+v", answer.Error)
	}
	if !strings.Contains(answer.Result.Output, `"templates":[]`) {
		t.Fatalf("read output = %s", answer.Result.Output)
	}
}

func TestTemplatesRoundTrip(t *testing.T) {
	storage := storageStub{}
	save, _ := json.Marshal(map[string]any{
		"op": "save",
		"templates": []map[string]any{{
			"id":   "order",
			"name": "订单",
			"fields": []map[string]string{{
				"name":    "订单号",
				"pattern": `订单号[：:\s]*([A-Z]{2}[0-9]{6})`,
			}},
		}},
	})
	answer := invoke(t, request(t, "extract.templates", string(save)), storage)
	if !answer.OK {
		t.Fatalf("save failed: %+v", answer.Error)
	}
	if _, ok := storage["templates.json"]; !ok {
		t.Fatal("save wrote nothing to storage")
	}
	read, _ := json.Marshal(map[string]string{"op": "read"})
	answer = invoke(t, request(t, "extract.templates", string(read)), storage)
	if !answer.OK {
		t.Fatalf("read failed: %+v", answer.Error)
	}
	if !strings.Contains(answer.Result.Output, "订单") {
		t.Fatalf("read output = %s", answer.Result.Output)
	}
}

func TestTemplatesSaveRefusesABrokenPattern(t *testing.T) {
	save, _ := json.Marshal(map[string]any{
		"op": "save",
		"templates": []map[string]any{{
			"id":   "broken",
			"name": "坏模板",
			"fields": []map[string]string{{
				"name":    "坏",
				"pattern": "([",
			}},
		}},
	})
	answer := invoke(t, request(t, "extract.templates", string(save)), storageStub{})
	if answer.OK {
		t.Fatal("a broken pattern was accepted")
	}
	if answer.Error == nil || !strings.Contains(answer.Error.Message, "正则表达式无效") {
		t.Fatalf("error = %+v", answer.Error)
	}
}

func TestKeyInfoCopiesTheSummary(t *testing.T) {
	save, _ := json.Marshal(map[string]any{
		"op": "save",
		"templates": []map[string]any{{
			"id":   "order",
			"name": "订单",
			"fields": []map[string]string{{
				"name":    "订单号",
				"pattern": `订单号[：:\s]*([A-Z]{2}[0-9]{6})`,
			}},
		}},
	})
	storage := storageStub{}
	if answer := invoke(t, request(t, "extract.templates", string(save)), storage); !answer.OK {
		t.Fatalf("save failed: %+v", answer.Error)
	}
	answer := invoke(t, request(t, "extract.keyinfo", "订单号：AB123456，电话 "+samplePhone), storage)
	if !answer.OK {
		t.Fatalf("keyinfo failed: %+v", answer.Error)
	}
	if answer.Result.Effect != "copy" {
		t.Fatalf("effect = %q", answer.Result.Effect)
	}
	if !strings.Contains(answer.Result.Output, "订单号：AB123456") ||
		!strings.Contains(answer.Result.Output, "手机号："+samplePhone) {
		t.Fatalf("summary = %q", answer.Result.Output)
	}
}

func TestKeyInfoWithoutAMatchFails(t *testing.T) {
	answer := invoke(t, request(t, "extract.keyinfo", "这里没有可识别的信息"), storageStub{})
	if answer.OK {
		t.Fatal("keyinfo succeeded on unrecognized text")
	}
	if answer.Error == nil || answer.Error.Message == "" {
		t.Fatalf("error = %+v", answer.Error)
	}
}

func TestUnknownCommandIsRefused(t *testing.T) {
	answer := invoke(t, request(t, "extract.unknown", "x"), storageStub{})
	if answer.OK {
		t.Fatal("unknown command was accepted")
	}
}
