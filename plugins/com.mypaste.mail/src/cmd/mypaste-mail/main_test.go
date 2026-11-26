package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/hook"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/imap"
)

// --- a stand-in host ------------------------------------------------------

type fakeHost struct {
	mu    sync.Mutex
	files map[string][]byte
}

func newHost(t *testing.T) *fakeHost {
	t.Helper()
	return &fakeHost{files: map[string][]byte{}}
}

func (h *fakeHost) serve(in io.Reader, out io.Writer) {
	reader := bufio.NewReader(in)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return
		}
		var call struct {
			Type   string          `json:"type"`
			ID     string          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(line, &call); err != nil || call.Type != "hostCall" {
			return
		}
		result, failure := h.call(call.Method, call.Params)
		reply := map[string]any{"type": "hostCallResult", "id": call.ID, "ok": failure == ""}
		if failure != "" {
			reply["error"] = failure
		} else {
			reply["result"] = result
		}
		encoded, err := json.Marshal(reply)
		if err != nil {
			return
		}
		if _, err := out.Write(append(encoded, '\n')); err != nil {
			return
		}
	}
}

func (h *fakeHost) call(method string, params json.RawMessage) (any, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var values map[string]string
	if err := json.Unmarshal(params, &values); err != nil {
		return nil, "参数无法读取"
	}
	key := values["key"]
	switch method {
	case "read":
		data, present := h.files[key]
		if !present {
			return nil, "存储项不存在"
		}
		return map[string]any{
			"key": key, "data": base64.StdEncoding.EncodeToString(data), "size": len(data),
		}, ""
	case "write":
		data, err := base64.StdEncoding.DecodeString(values["data"])
		if err != nil {
			return nil, "内容无法解码"
		}
		h.files[key] = data
		return map[string]any{"key": key, "size": len(data)}, ""
	case "delete":
		delete(h.files, key)
		return map[string]any{"key": key}, ""
	default:
		return nil, "未知的存储操作"
	}
}

// --- helpers --------------------------------------------------------------

func invoke(t *testing.T, host *fakeHost, request map[string]any) (answer, string) {
	t.Helper()
	hostIn, runtimeOut := io.Pipe()
	runtimeIn, hostOut := io.Pipe()
	go host.serve(hostIn, hostOut)
	defer func() {
		hostIn.Close()
		runtimeOut.Close()
		runtimeIn.Close()
		hostOut.Close()
	}()
	// The host conversation is fresh for each invocation, like the real host's
	// one process per call.
	client := hook.NewClient(runtimeIn, runtimeOut)
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	output, err := run(context.Background(), client, invocation{
		ID: "call-1", Method: "invoke", CommandID: commandRequest,
		Input: &input{Type: "text/plain", Text: string(encoded)},
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var reply answer
	if err := json.Unmarshal([]byte(output), &reply); err != nil {
		t.Fatalf("answer %q: %v", output, err)
	}
	return reply, output
}

func TestLoadDefaults(t *testing.T) {
	host := newHost(t)
	reply, _ := invoke(t, host, map[string]any{"action": "load"})
	if !reply.OK || reply.Version != Version {
		t.Fatalf("load = %+v", reply)
	}
	if len(reply.Accounts) != 0 {
		t.Errorf("accounts = %+v", reply.Accounts)
	}
	if reply.Prefs == nil || reply.Prefs.Limit != 40 || !reply.Prefs.Preview {
		t.Errorf("prefs = %+v", reply.Prefs)
	}
	if reply.Local == nil || reply.Local.Flagged == nil || reply.Local.Snoozed == nil {
		t.Errorf("local = %+v", reply.Local)
	}
}

func TestAccountSaveKeepsThePasswordPrivate(t *testing.T) {
	host := newHost(t)
	reply, output := invoke(t, host, map[string]any{
		"action": "account.save",
		"account": map[string]any{
			"address": "writer@example.com", "host": "imap.example.com",
			"provider": "custom", "password": "app-password",
		},
	})
	if !reply.OK || reply.SavedID == "" {
		t.Fatalf("save = %+v", reply)
	}
	if strings.Contains(output, "app-password") {
		t.Errorf("the answer carried the password: %s", output)
	}
	if len(reply.Accounts) != 1 || !reply.Accounts[0].HasPassword {
		t.Fatalf("accounts = %+v", reply.Accounts)
	}
	stored, present := host.files["accounts.json"]
	if !present || !strings.Contains(string(stored), "app-password") {
		t.Errorf("stored document = %q", stored)
	}

	again, _ := invoke(t, host, map[string]any{
		"action": "account.save",
		"account": map[string]any{
			"id": reply.SavedID, "address": "writer@example.com",
			"host": "imap.example.com", "provider": "custom", "name": "工作邮箱",
		},
	})
	if !again.OK || len(again.Accounts) != 1 || again.Accounts[0].Name != "工作邮箱" {
		t.Fatalf("edit = %+v", again)
	}
	if !again.Accounts[0].HasPassword {
		t.Error("an edit without a password dropped the stored one")
	}
}

func TestAccountSaveRequiresAPasswordForANewMailbox(t *testing.T) {
	host := newHost(t)
	reply, _ := invoke(t, host, map[string]any{
		"action": "account.save",
		"account": map[string]any{
			"address": "writer@example.com", "host": "imap.example.com",
		},
	})
	if reply.OK || reply.Error == nil {
		t.Fatalf("save = %+v", reply)
	}
	if !strings.Contains(reply.Error.Message, "授权码") {
		t.Errorf("message = %q", reply.Error.Message)
	}
}

func TestPrefsSaveValidates(t *testing.T) {
	host := newHost(t)
	bad, _ := invoke(t, host, map[string]any{
		"action": "prefs.save",
		"prefs":  map[string]any{"limit": 5, "markSeen": true, "preview": true},
	})
	if bad.OK || bad.Error == nil {
		t.Fatalf("bad prefs = %+v", bad)
	}
	good, _ := invoke(t, host, map[string]any{
		"action": "prefs.save",
		"prefs":  map[string]any{"limit": 60, "markSeen": false, "preview": false},
	})
	if !good.OK || good.Prefs == nil || good.Prefs.Limit != 60 || good.Prefs.MarkSeen {
		t.Fatalf("good prefs = %+v", good)
	}
	loaded, _ := invoke(t, host, map[string]any{"action": "load"})
	if loaded.Prefs == nil || loaded.Prefs.Limit != 60 {
		t.Errorf("reloaded prefs = %+v", loaded.Prefs)
	}
}

func TestRemoveAccountClearsItsMarks(t *testing.T) {
	host := newHost(t)
	reply, _ := invoke(t, host, map[string]any{
		"action": "account.save",
		"account": map[string]any{
			"address": "writer@example.com", "host": "imap.example.com",
			"password": "app-password",
		},
	})
	if !reply.OK {
		t.Fatalf("save = %+v", reply)
	}
	id := reply.SavedID
	key := id + "|5"
	saved, _ := invoke(t, host, map[string]any{
		"action": "local.save",
		"local": map[string]any{
			"flagged": map[string]bool{key: true},
			"snoozed": map[string]int64{key: 1_800_000_000_000},
		},
	})
	if !saved.OK || !saved.Local.Flagged[key] {
		t.Fatalf("local save = %+v", saved)
	}
	removed, _ := invoke(t, host, map[string]any{"action": "account.remove", "id": id})
	if !removed.OK || len(removed.Accounts) != 0 {
		t.Fatalf("remove = %+v", removed)
	}
	loaded, _ := invoke(t, host, map[string]any{"action": "load"})
	if loaded.Local == nil || len(loaded.Local.Flagged) != 0 || len(loaded.Local.Snoozed) != 0 {
		t.Errorf("marks survived the removal: %+v", loaded.Local)
	}
}

func TestUnknownActionAndBadInvocation(t *testing.T) {
	host := newHost(t)
	reply, _ := invoke(t, host, map[string]any{"action": "send"})
	if reply.OK || reply.Error == nil {
		t.Fatalf("unknown action = %+v", reply)
	}
	client := hook.NewClient(strings.NewReader(""), io.Discard)
	if _, err := run(context.Background(), client, invocation{
		ID: "x", Method: "invoke", CommandID: "other",
		Input: &input{Type: "text/plain", Text: "{}"},
	}); err == nil {
		t.Error("a foreign command id was accepted")
	}
	if _, err := run(context.Background(), client, invocation{
		ID: "x", Method: "invoke", CommandID: commandRequest,
		Input: &input{Type: "text/plain", Text: "not json"},
	}); err == nil {
		t.Error("a malformed request was accepted")
	}
}

func TestSeenNeedsAValue(t *testing.T) {
	host := newHost(t)
	reply, _ := invoke(t, host, map[string]any{"action": "seen", "id": "abcdefabcdef", "uid": 5})
	if reply.OK || reply.Error == nil {
		t.Fatalf("seen without a value = %+v", reply)
	}
}

func TestFailureMapping(t *testing.T) {
	mapped := failureOf(&imap.AuthError{Server: "NO bad password"})
	if mapped.Code != "auth" || !strings.Contains(mapped.Message, "应用专用密码") {
		t.Errorf("auth mapping = %+v", mapped)
	}
}
