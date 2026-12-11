package main

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/hook"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/imap"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/oauth"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/store"
)

// --- a stand-in host ------------------------------------------------------

type fakeHost struct {
	mu    sync.Mutex
	files map[string][]byte
	// network is the body the host proxy answers a translate request with.
	network string
	// networkStatus and networkBodies override the answer per host, so a test
	// can fail one service while the other one still answers.
	networkStatus map[string]int
	networkBodies map[string]string
	networked     []struct {
		URL    string `json:"url"`
		Method string `json:"method"`
		Body   string `json:"body"`
	}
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
			Type    string          `json:"type"`
			ID      string          `json:"id"`
			Service string          `json:"service"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(line, &call); err != nil || call.Type != "hostCall" {
			return
		}
		result, failure := h.call(call.Service, call.Method, call.Params)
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

func (h *fakeHost) call(service, method string, params json.RawMessage) (any, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if service == "network.outbound" {
		var request struct {
			URL    string `json:"url"`
			Method string `json:"method"`
			Body   string `json:"body"`
		}
		if err := json.Unmarshal(params, &request); err != nil {
			return nil, "参数无法读取"
		}
		h.networked = append(h.networked, request)
		host := ""
		if parsed, err := url.Parse(request.URL); err == nil {
			host = parsed.Host
		}
		status := h.networkStatus[host]
		if status == 0 {
			status = 200
		}
		body := h.network
		if alternative, ok := h.networkBodies[host]; ok {
			body = alternative
		}
		return map[string]any{"status": status, "body": body}, ""
	}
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
	if reply.Local == nil || reply.Local.Flagged == nil || reply.Local.Snoozed == nil ||
		reply.Local.ReadAt == nil {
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
			"readAt":  map[string]int64{key: 1_800_000_123_000},
		},
	})
	if !saved.OK || !saved.Local.Flagged[key] || saved.Local.ReadAt[key] != 1_800_000_123_000 {
		t.Fatalf("local save = %+v", saved)
	}
	removed, _ := invoke(t, host, map[string]any{"action": "account.remove", "id": id})
	if !removed.OK || len(removed.Accounts) != 0 {
		t.Fatalf("remove = %+v", removed)
	}
	loaded, _ := invoke(t, host, map[string]any{"action": "load"})
	if loaded.Local == nil || len(loaded.Local.Flagged) != 0 || len(loaded.Local.Snoozed) != 0 ||
		len(loaded.Local.ReadAt) != 0 {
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

func TestMarkNeedsAValueAndLetters(t *testing.T) {
	host := newHost(t)
	reply, _ := invoke(t, host, map[string]any{"action": "mark", "id": "abcdefabcdef", "uids": []uint32{5}})
	if reply.OK || reply.Error == nil {
		t.Fatalf("mark without a value = %+v", reply)
	}
	reply, _ = invoke(t, host, map[string]any{"action": "mark", "id": "abcdefabcdef", "seen": true})
	if reply.OK || reply.Error == nil {
		t.Fatalf("mark without letters = %+v", reply)
	}
	reply, _ = invoke(t, host, map[string]any{"action": "move", "id": "abcdefabcdef", "uids": []uint32{5}})
	if reply.OK || reply.Error == nil {
		t.Fatalf("move without a folder = %+v", reply)
	}
}

func TestMarkCachedFollowsTheChosenLetters(t *testing.T) {
	messages := []store.Message{{UID: 3}, {UID: 5}, {UID: 8}}
	markCached(messages, []uint32{3, 8}, true)
	if !messages[0].Seen || messages[1].Seen || !messages[2].Seen {
		t.Errorf("flags = %+v", messages)
	}
}

func TestUnreadMergesEachMailboxWindow(t *testing.T) {
	host := newHost(t)
	first := store.AccountID("imap.example.com", "first@example.com")
	second := store.AccountID("imap.example.com", "second@example.com")
	accounts, err := store.EncodeAccounts([]store.Account{
		{ID: first, Name: "工作", Address: "first@example.com",
			Host: "imap.example.com", Username: "first@example.com"},
		{ID: second, Address: "second@example.com",
			Host: "imap.example.com", Username: "second@example.com"},
	})
	if err != nil {
		t.Fatalf("encode accounts: %v", err)
	}
	host.files["accounts.json"] = accounts
	caches, err := store.EncodeCaches(map[string]store.Cache{
		first: {Messages: []store.Message{
			{UID: 9, Subject: "读过的", Seen: true},
			{UID: 8, Subject: "没读的", Seen: false},
		}},
		// This mailbox's window holds no unread letter, so it must not appear.
		second: {Messages: []store.Message{{UID: 2, Subject: "旧信", Seen: true}}},
	})
	if err != nil {
		t.Fatalf("encode caches: %v", err)
	}
	host.files["cache.json"] = caches
	reply, _ := invoke(t, host, map[string]any{"action": "unread"})
	if !reply.OK {
		t.Fatalf("unread = %+v", reply)
	}
	if len(reply.Unread) != 1 {
		t.Fatalf("groups = %+v", reply.Unread)
	}
	group := reply.Unread[0]
	if group.Account != first || group.Name != "工作" || group.Address != "first@example.com" {
		t.Errorf("group identity = %+v", group)
	}
	if len(group.Messages) != 1 || group.Messages[0].UID != 8 || group.Messages[0].Seen {
		t.Errorf("group letters = %+v", group.Messages)
	}
	// The merged view is read from the local windows: it must not open a
	// connection or touch the network.
	if len(host.networked) != 0 {
		t.Errorf("the merged view went to the network: %+v", host.networked)
	}
}

// 今天已读 is merged across every mailbox, so the page needs each mailbox's
// whole window — read letters included — not just its unread ones.
func TestWindowsCarryEachMailboxWholeWindow(t *testing.T) {
	host := newHost(t)
	first := store.AccountID("imap.example.com", "first@example.com")
	second := store.AccountID("imap.example.com", "second@example.com")
	accounts, err := store.EncodeAccounts([]store.Account{
		{ID: first, Name: "工作", Address: "first@example.com",
			Host: "imap.example.com", Username: "first@example.com"},
		{ID: second, Address: "second@example.com",
			Host: "imap.example.com", Username: "second@example.com"},
	})
	if err != nil {
		t.Fatalf("encode accounts: %v", err)
	}
	host.files["accounts.json"] = accounts
	caches, err := store.EncodeCaches(map[string]store.Cache{
		first: {Total: 2841, Messages: []store.Message{
			{UID: 9, Subject: "读过的", Seen: true},
			{UID: 8, Subject: "没读的", Seen: false},
		}},
		second: {Total: 77, Messages: []store.Message{{UID: 2, Subject: "也读过", Seen: true}}},
	})
	if err != nil {
		t.Fatalf("encode caches: %v", err)
	}
	host.files["cache.json"] = caches
	reply, _ := invoke(t, host, map[string]any{"action": "windows"})
	if !reply.OK {
		t.Fatalf("windows = %+v", reply)
	}
	if len(reply.Windows) != 2 {
		t.Fatalf("windows = %+v", reply.Windows)
	}
	if group := reply.Windows[0]; group.Account != first || group.Total != 2841 ||
		len(group.Messages) != 2 ||
		group.Messages[0].UID != 9 || !group.Messages[0].Seen ||
		group.Messages[1].UID != 8 || group.Messages[1].Seen {
		t.Errorf("first window = %+v", group)
	}
	if group := reply.Windows[1]; group.Account != second || group.Total != 77 ||
		len(group.Messages) != 1 || !group.Messages[0].Seen {
		t.Errorf("second window = %+v", group)
	}
	if len(host.networked) != 0 {
		t.Errorf("the window answer went to the network: %+v", host.networked)
	}
}

func TestForgetCachedGivesThePagingRoomBack(t *testing.T) {
	messages := []store.Message{{UID: 4}, {UID: 6}, {UID: 9}}
	kept, removed := forgetCached(messages, []uint32{6, 9, 11})
	if removed != 2 || len(kept) != 1 || kept[0].UID != 4 {
		t.Errorf("kept = %+v, removed = %d", kept, removed)
	}
}

func TestFolderViewsOrderSpecialsAndDecodeNames(t *testing.T) {
	boxes := []imap.Mailbox{
		{Name: "INBOX", Delim: "/", Flags: []string{`\HasNoChildren`}},
		{Name: "&XfJT0ZAB-", Delim: "/", Flags: []string{`\Sent`}},
		{Name: "Archive", Delim: "/", Flags: []string{`\Archive`}},
		{Name: "Receipts", Delim: "/", Flags: []string{`\HasNoChildren`}},
		{Name: "Projects", Delim: "/", Flags: []string{`\Noselect`, `\HasChildren`}},
		{Name: "[Gmail]/Drafts", Delim: "/", Flags: []string{`\Drafts`}},
	}
	views := folderViews(boxes)
	if len(views) != 4 {
		t.Fatalf("views = %+v", views)
	}
	if views[0].Label != "已发送" || views[0].Name != "&XfJT0ZAB-" {
		t.Errorf("first = %+v", views[0])
	}
	if views[1].Label != "Drafts" || views[2].Label != "Archive" {
		t.Errorf("specials = %+v", views)
	}
	if views[3].Label != "Receipts" {
		t.Errorf("last = %+v", views[3])
	}
}

func TestFailureMapping(t *testing.T) {
	mapped := failureOf(&imap.AuthError{Server: "NO bad password"})
	if mapped.Code != "auth" || !strings.Contains(mapped.Message, "应用专用密码") {
		t.Errorf("auth mapping = %+v", mapped)
	}
}

// A handshake the peer dropped reads as a dropped connection with the number
// of tries, not as a bare 「无法连接 …：EOF」.
func TestDroppedHandshakeWording(t *testing.T) {
	mapped := failureOf(&imap.NetworkError{
		Address: "imap.gmail.com:993", Err: io.EOF, Attempts: 3,
	})
	if mapped.Code != "network" {
		t.Fatalf("code = %q", mapped.Code)
	}
	if !strings.Contains(mapped.Message, "被对端中断") || !strings.Contains(mapped.Message, "试了 3 次") {
		t.Errorf("message = %q", mapped.Message)
	}
	// A certificate failure still names the certificate, never the retry.
	mapped = failureOf(&imap.NetworkError{
		Address: "imap.gmail.com:993", Attempts: 1,
		Err: x509.UnknownAuthorityError{},
	})
	if !strings.Contains(mapped.Message, "证书") {
		t.Errorf("certificate message = %q", mapped.Message)
	}
}

// --- the incremental window ----------------------------------------------

func TestTrimWindowKeepsTheNewestAndBumpsHigh(t *testing.T) {
	window := store.Cache{UIDValidity: 7, Messages: []store.Message{
		{UID: 3, Subject: "three", Seen: true}, {UID: 9, Subject: "nine", Seen: true},
		{UID: 1, Subject: "one", Seen: true},
	}}
	trimmed, err := trimWindow(window, 2, 0)
	if err != nil {
		t.Fatalf("trimWindow: %v", err)
	}
	if trimmed.UIDValidity != 7 || trimmed.High != 9 {
		t.Fatalf("window = %+v", trimmed)
	}
	if len(trimmed.Messages) != 2 || trimmed.Messages[0].UID != 9 || trimmed.Messages[1].UID != 3 {
		t.Fatalf("messages = %+v", trimmed.Messages)
	}
}

// The list never shrinks past an unread letter it already holds: reading is
// what lets the window settle back to the configured size.
func TestTrimWindowKeepsUnreadRows(t *testing.T) {
	window := store.Cache{UIDValidity: 7, Messages: []store.Message{
		{UID: 30, Seen: true}, {UID: 20, Seen: true}, {UID: 10, Seen: false},
	}}
	trimmed, err := trimWindow(window, 2, 0)
	if err != nil {
		t.Fatalf("trimWindow: %v", err)
	}
	if len(trimmed.Messages) != 3 || trimmed.Messages[2].UID != 10 {
		t.Fatalf("an unread row was trimmed: %+v", trimmed.Messages)
	}
	window.Messages[2].Seen = true
	again, err := trimWindow(window, 2, 0)
	if err != nil || len(again.Messages) != 2 {
		t.Fatalf("read rows did not settle: %+v, %v", again.Messages, err)
	}
	// The window never grows past what one sync can hold.
	wide := store.Cache{UIDValidity: 7}
	for uid := uint32(1); uid <= 200; uid++ {
		wide.Messages = append(wide.Messages, store.Message{UID: uid})
	}
	capped, err := trimWindow(wide, store.MaxLimit, 0)
	if err != nil || len(capped.Messages) != store.MaxLimit {
		t.Fatalf("capped = %d rows, %v", len(capped.Messages), err)
	}
}

// A sync after the person scrolled further down keeps every loaded page: the
// floor is the cached window's own depth, up to MaxCacheMessages.
func TestTrimWindowKeepsLoadedPages(t *testing.T) {
	window := store.Cache{UIDValidity: 7}
	for uid := uint32(1); uid <= 150; uid++ {
		window.Messages = append(window.Messages, store.Message{UID: uid, Seen: true})
	}
	trimmed, err := trimWindow(window, 40, len(window.Messages))
	if err != nil || len(trimmed.Messages) != 150 {
		t.Fatalf("loaded pages = %d rows, %v", len(trimmed.Messages), err)
	}
	trimmed, err = trimWindow(window, 40, 0)
	if err != nil || len(trimmed.Messages) != 40 {
		t.Fatalf("floor 0 = %d rows, %v", len(trimmed.Messages), err)
	}
}

// Scrolling loads pages below the cached window, one configured page at a
// time, and stops saying so when the mailbox has nothing older.
func TestOlderWindowPagesBelowTheCache(t *testing.T) {
	cache := store.Cache{UIDValidity: 3, High: 7, Messages: []store.Message{
		{UID: 7, Seen: true}, {UID: 6, Seen: true},
	}}
	folder := &fakeFolder{uids: []uint32{1, 2, 3, 4, 5, 6, 7}}
	page, fetched, atEnd, err := olderWindow(context.Background(), folder, cache, 3, 0)
	if err != nil {
		t.Fatalf("olderWindow: %v", err)
	}
	if fetched != 3 || atEnd {
		t.Fatalf("fetched = %d, atEnd = %v", fetched, atEnd)
	}
	if got := entryUIDs(page.Messages); !reflect.DeepEqual(got, []uint32{3, 4, 5, 6, 7}) {
		t.Fatalf("window = %v", got)
	}
	if len(folder.fetched) != 1 || !reflect.DeepEqual(folder.fetched[0], []uint32{3, 4, 5}) {
		t.Fatalf("fetched uids = %v", folder.fetched)
	}
	// The second page reaches the oldest letter and says the list ends.
	page, fetched, atEnd, err = olderWindow(context.Background(), folder, page, 3, 0)
	if err != nil || fetched != 2 || !atEnd {
		t.Fatalf("second page: fetched = %d, atEnd = %v, %v", fetched, atEnd, err)
	}
	if got := entryUIDs(page.Messages); !reflect.DeepEqual(got, []uint32{1, 2, 3, 4, 5, 6, 7}) {
		t.Fatalf("window = %v", got)
	}
}

// The cache ceiling bounds the paging: the page before the last one still
// fills the window, and a full window asks the server for nothing.
func TestOlderWindowStopsAtTheCacheCeiling(t *testing.T) {
	cache := store.Cache{UIDValidity: 3}
	for uid := uint32(3); uid <= uint32(store.MaxCacheMessages)+1; uid++ {
		cache.Messages = append(cache.Messages, store.Message{UID: uid, Seen: true})
	}
	folder := &fakeFolder{uids: []uint32{1, 2, 3}}
	page, fetched, atEnd, err := olderWindow(context.Background(), folder, cache, 40, 0)
	if err != nil || fetched != 1 || !atEnd {
		t.Fatalf("fetched = %d, atEnd = %v, %v", fetched, atEnd, err)
	}
	if len(page.Messages) != store.MaxCacheMessages {
		t.Fatalf("window = %d rows", len(page.Messages))
	}
	folder.fetched = nil
	_, fetched, atEnd, err = olderWindow(context.Background(), folder, page, 40, 0)
	if err != nil || fetched != 0 || !atEnd || len(folder.fetched) != 0 {
		t.Fatalf("full window: fetched = %d, atEnd = %v, %v", fetched, atEnd, err)
	}
}

func TestCacheEntryKeepsOnlyListFields(t *testing.T) {
	record := imap.Record{
		UID: 42, Flags: []string{`\Seen`}, Size: 320,
		Header: []byte("From: Ada <ada@example.com>\r\n" +
			"Subject: 周报\r\nDate: Mon, 2 Jan 2006 15:04:05 -0700\r\n" +
			"Content-Type: text/plain; charset=utf-8\r\n\r\n"),
		Text: []byte("Body snippet that belongs on the list row."),
	}
	entry := cacheEntry(record, 512)
	if entry.UID != 42 || entry.From != "Ada" || entry.Sender != "ada@example.com" {
		t.Fatalf("entry = %+v", entry)
	}
	if entry.Subject != "周报" || !entry.Seen || entry.Size != 320 {
		t.Fatalf("entry = %+v", entry)
	}
	if entry.Date != "2006-01-02T15:04:05-07:00" {
		t.Fatalf("date = %q", entry.Date)
	}
	if entry.Preview != "Body snippet that belongs on the list row." {
		t.Fatalf("preview = %q", entry.Preview)
	}
	// With previews switched off only the header fields are kept.
	lean := cacheEntry(record, 0)
	if lean.Preview != "" {
		t.Fatalf("lean preview = %q", lean.Preview)
	}
}

func TestCacheEntryFallsBackToInternalDate(t *testing.T) {
	record := imap.Record{UID: 5, Header: []byte("Subject: no date\r\n\r\n"),
		InternalDate: time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)}
	entry := cacheEntry(record, 0)
	if entry.Date != "2024-05-06T07:08:09Z" {
		t.Fatalf("date = %q", entry.Date)
	}
}

func TestViewOfCarriesTheSender(t *testing.T) {
	view := viewOf(store.Message{UID: 8, From: "Ada", Sender: "ada@example.com",
		Subject: "Hi", Date: "2024-01-01T00:00:00Z", Size: 10, Seen: true})
	if view.UID != 8 || view.From.Name != "Ada" || view.From.Address != "ada@example.com" {
		t.Fatalf("view = %+v", view)
	}
	if view.Subject != "Hi" || !view.Seen || view.Size != 10 {
		t.Fatalf("view = %+v", view)
	}
}

func TestEntryUIDsAreAscending(t *testing.T) {
	uids := entryUIDs([]store.Message{{UID: 9}, {UID: 2}, {UID: 5}})
	want := []uint32{2, 5, 9}
	if len(uids) != len(want) {
		t.Fatalf("uids = %v", uids)
	}
	for index := range want {
		if uids[index] != want[index] {
			t.Fatalf("uids = %v", uids)
		}
	}
	if minInt(3, 7) != 3 || minInt(7, 3) != 3 {
		t.Fatal("minInt picks the smaller number")
	}
}

// --- the incremental fold -------------------------------------------------

type fakeFolder struct {
	uids     []uint32
	flags    map[uint32][]string
	searched []uint32
	fetched  [][]uint32
	preview  int
}

func (f *fakeFolder) SearchSince(_ context.Context, uid uint32) ([]uint32, error) {
	f.searched = append(f.searched, uid)
	var out []uint32
	for _, value := range f.uids {
		if value >= uid {
			out = append(out, value)
		}
	}
	return out, nil
}

func (f *fakeFolder) SearchAll(context.Context) ([]uint32, error) {
	return append([]uint32(nil), f.uids...), nil
}

func (f *fakeFolder) FetchFlags(_ context.Context, uids []uint32) (map[uint32][]string, error) {
	out := map[uint32][]string{}
	for _, uid := range uids {
		if set, ok := f.flags[uid]; ok {
			out[uid] = set
		}
	}
	return out, nil
}

func (f *fakeFolder) FetchSummaries(_ context.Context, uids []uint32, preview int) ([]imap.Record, error) {
	f.fetched = append(f.fetched, append([]uint32(nil), uids...))
	f.preview = preview
	out := make([]imap.Record, 0, len(uids))
	for _, uid := range uids {
		out = append(out, imap.Record{UID: uid,
			Header:       []byte("Subject: message " + strconv.FormatUint(uint64(uid), 10) + "\r\n\r\n"),
			InternalDate: time.Date(2026, 11, 26, 8, 0, int(uid), 0, time.UTC)})
	}
	return out, nil
}

func TestReconcileDownloadsOnlyWhatArrived(t *testing.T) {
	cache := store.Cache{UIDValidity: 4, High: 10, Messages: []store.Message{
		{UID: 10, Subject: "ten"}, {UID: 9, Subject: "nine"},
	}}
	folder := &fakeFolder{
		uids: []uint32{10, 12}, flags: map[uint32][]string{10: {`\Seen`}},
	}
	window, fetched, _, err := reconcile(context.Background(), folder, cache, 40, 0)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	// The window asks from its own lowest UID, so a deletion is noticed too.
	if len(folder.searched) != 1 || folder.searched[0] != 9 {
		t.Fatalf("searched = %v", folder.searched)
	}
	// Only the UID above the high mark is downloaded; 10 keeps its row and
	// takes the flag another device set.
	if len(folder.fetched) != 1 || len(folder.fetched[0]) != 1 || folder.fetched[0][0] != 12 {
		t.Fatalf("fetched = %v", folder.fetched)
	}
	if fetched != 1 {
		t.Fatalf("fetched count = %d", fetched)
	}
	if window.High != 12 || window.UIDValidity != 4 {
		t.Fatalf("window = %+v", window)
	}
	if len(window.Messages) != 2 || window.Messages[0].UID != 12 || window.Messages[1].UID != 10 {
		t.Fatalf("messages = %+v", window.Messages)
	}
	if !window.Messages[1].Seen {
		t.Fatal("the read flag from the server was not applied")
	}
}

// A sync keeps the paging depth instead of collapsing the window back to the
// configured limit: the fresh letter arrives and the list stays as deep as it
// was.
func TestReconcileKeepsPagesThePersonLoaded(t *testing.T) {
	// The cache is newest first, as NormalizeCache keeps it, and Extra records
	// the pages the person loaded below the configured limit of 40.
	cache := store.Cache{UIDValidity: 4, High: 150, Extra: 110}
	folder := &fakeFolder{flags: map[uint32][]string{}}
	for uid := uint32(1); uid <= 151; uid++ {
		folder.uids = append(folder.uids, uid)
	}
	for uid := 150; uid >= 1; uid-- {
		cache.Messages = append(cache.Messages, store.Message{UID: uint32(uid), Seen: true})
	}
	window, fetched, _, err := reconcile(context.Background(), folder, cache, 40, 0)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if fetched != 1 || len(window.Messages) != 150 || window.Messages[0].UID != 151 {
		t.Fatalf("fetched = %d, window = %d rows, first = %d",
			fetched, len(window.Messages), window.Messages[0].UID)
	}
	if window.Extra != 110 {
		t.Fatalf("paging depth lost: extra = %d", window.Extra)
	}
}

// A hundred letters landing between two fetches are all read into the window,
// even though the person asked for forty: none of them is jumped over only to
// resurface later as a message nobody can reach.
func TestABurstOfMailIsFetchedWhole(t *testing.T) {
	cache := store.Cache{UIDValidity: 4, High: 40}
	for uid := uint32(1); uid <= 40; uid++ {
		cache.Messages = append(cache.Messages, store.Message{UID: uid, Seen: true})
	}
	folder := &fakeFolder{flags: map[uint32][]string{}}
	for uid := uint32(1); uid <= 140; uid++ {
		folder.uids = append(folder.uids, uid)
	}
	window, fetched, skipped, err := reconcile(context.Background(), folder, cache, 40, 256)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if skipped != 0 || fetched != 100 {
		t.Fatalf("fetched = %d, skipped = %d", fetched, skipped)
	}
	if len(folder.fetched) != 1 || len(folder.fetched[0]) != 100 ||
		folder.fetched[0][0] != 41 || folder.fetched[0][99] != 140 {
		t.Fatalf("fetched = %v", folder.fetched)
	}
	if len(window.Messages) != 100 || window.Messages[0].UID != 140 ||
		window.Messages[99].UID != 41 || window.High != 140 {
		t.Fatalf("window = %d rows, high %d", len(window.Messages), window.High)
	}
}

// A burst wider than any window keeps the newest MaxLimit and says how many of
// the rest stayed on the server, rather than dropping them without a word.
func TestABurstWiderThanTheWindowIsCounted(t *testing.T) {
	cache := store.Cache{UIDValidity: 4, High: 40}
	for uid := uint32(1); uid <= 40; uid++ {
		cache.Messages = append(cache.Messages, store.Message{UID: uid, Seen: true})
	}
	folder := &fakeFolder{flags: map[uint32][]string{}}
	for uid := uint32(1); uid <= 240; uid++ {
		folder.uids = append(folder.uids, uid)
	}
	window, fetched, skipped, err := reconcile(context.Background(), folder, cache, 40, 0)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if fetched != store.MaxLimit || skipped != 100 {
		t.Fatalf("fetched = %d, skipped = %d", fetched, skipped)
	}
	if len(window.Messages) != store.MaxLimit || window.Messages[0].UID != 240 ||
		window.Messages[store.MaxLimit-1].UID != 141 {
		t.Fatalf("window = %d rows, top %d", len(window.Messages), window.Messages[0].UID)
	}
}

func TestFillWindowReadsTheNewestPage(t *testing.T) {
	folder := &fakeFolder{uids: []uint32{1, 2, 3, 4, 5}}
	window, fetched, err := fillWindow(context.Background(), folder,
		store.Cache{UIDValidity: 8}, 3, 0)
	if err != nil {
		t.Fatalf("fillWindow: %v", err)
	}
	if len(folder.fetched) != 1 || len(folder.fetched[0]) != 3 || folder.fetched[0][0] != 3 {
		t.Fatalf("fetched = %v", folder.fetched)
	}
	if fetched != 3 || window.High != 5 || window.UIDValidity != 8 {
		t.Fatalf("window = %+v, fetched = %d", window, fetched)
	}
	if len(window.Messages) != 3 || window.Messages[0].UID != 5 {
		t.Fatalf("messages = %+v", window.Messages)
	}
}

// --- the side-by-side translation -----------------------------------------

func TestTranslateUsesThePreferredService(t *testing.T) {
	host := newHost(t)
	host.network = `{"sentences":[{"trans":"你好，世界"}],"src":"en"}`
	reply, raw := invoke(t, host, map[string]any{
		"action": "translate", "text": "Hello world",
	})
	if !reply.OK || reply.Translation != "你好，世界" || reply.Target != "zh-CN" ||
		reply.Service != "google" {
		t.Fatalf("answer = %s", raw)
	}
	if len(host.networked) != 1 || host.networked[0].Method != "POST" {
		t.Fatalf("networked = %+v", host.networked)
	}
	if !strings.Contains(host.networked[0].URL, "translate.googleapis.com") {
		t.Fatalf("url = %q", host.networked[0].URL)
	}

	// The person picked MyMemory in the settings sheet: it answers first.
	host.files[prefsKey] = []byte(`{"translateService":"mymemory"}`)
	host.networked = nil
	host.networkBodies = map[string]string{
		"api.mymemory.translated.net": `{"responseData":{"translatedText":"你好，世界","detectedLanguage":"en"},"responseStatus":200,"quotaFinished":false}`,
	}
	reply, raw = invoke(t, host, map[string]any{
		"action": "translate", "text": "Hello world",
	})
	if !reply.OK || reply.Translation != "你好，世界" || reply.Service != "mymemory" {
		t.Fatalf("answer = %s", raw)
	}
	if len(host.networked) != 1 || host.networked[0].Method != "GET" ||
		!strings.Contains(host.networked[0].URL, "api.mymemory.translated.net") {
		t.Fatalf("networked = %+v", host.networked)
	}
}

func TestTranslateFallsBackWhenThePreferredServiceFails(t *testing.T) {
	host := newHost(t)
	// Google rate-limits the request; MyMemory still answers, so the reader
	// keeps its translation and the answer says which service spoke.
	host.networkStatus = map[string]int{"translate.googleapis.com": 429}
	host.networkBodies = map[string]string{
		"api.mymemory.translated.net": `{"responseData":{"translatedText":"你好，世界"},"responseStatus":200}`,
	}
	reply, raw := invoke(t, host, map[string]any{
		"action": "translate", "text": "Hello world",
	})
	if !reply.OK || reply.Translation != "你好，世界" || reply.Service != "mymemory" {
		t.Fatalf("answer = %s", raw)
	}
	if len(host.networked) != 2 {
		t.Fatalf("networked = %+v", host.networked)
	}
	if !strings.Contains(host.networked[0].URL, "translate.googleapis.com") ||
		!strings.Contains(host.networked[1].URL, "api.mymemory.translated.net") {
		t.Fatalf("order = %+v", host.networked)
	}
}

func TestTranslateNamesBothServicesWhenBothFail(t *testing.T) {
	host := newHost(t)
	host.networkStatus = map[string]int{
		"translate.googleapis.com":    503,
		"api.mymemory.translated.net": 429,
	}
	_, raw := invoke(t, host, map[string]any{
		"action": "translate", "text": "Hello world",
	})
	if !strings.Contains(raw, "翻译服务不可用") ||
		!strings.Contains(raw, "Google") || !strings.Contains(raw, "MyMemory") {
		t.Fatalf("answer = %s", raw)
	}
}

func TestTranslateRefusesAnUnnamedTarget(t *testing.T) {
	host := newHost(t)
	_, raw := invoke(t, host, map[string]any{
		"action": "translate", "text": "Hello", "target": "zh_CN;drop",
	})
	if !strings.Contains(raw, "目标语言无效") {
		t.Fatalf("answer = %s", raw)
	}
	if len(host.networked) != 0 {
		t.Fatalf("a refused target reached the network: %+v", host.networked)
	}
}

// --- finishing a browser login from a pasted address -----------------------

func saveBrowserAccount(t *testing.T, host *fakeHost) string {
	t.Helper()
	saved, _ := invoke(t, host, map[string]any{
		"action": "account.save",
		"account": map[string]any{
			"address": "writer@example.com", "provider": "gmail",
			"host": "imap.gmail.com", "port": 993, "auth": "oauth",
		},
	})
	if !saved.OK || saved.SavedID == "" {
		t.Fatalf("save = %+v", saved)
	}
	return saved.SavedID
}

func startPending(t *testing.T, host *fakeHost, accountID string, startedAt time.Time) {
	t.Helper()
	raw, err := json.Marshal(pendingLogin{
		AccountID: accountID,
		Flow: oauth.Pending{
			Provider: "gmail", ClientID: "test-client",
			RedirectURI: "http://127.0.0.1:51507/", State: "the-one",
			Verifier: "verifier-of-this-login",
		},
		StartedAt: startedAt.Unix(),
	})
	if err != nil {
		t.Fatalf("marshal pending: %v", err)
	}
	host.files[pendingKey] = raw
}

func TestFinishAuthWithoutAStartedLogin(t *testing.T) {
	host := newHost(t)
	reply, _ := invoke(t, host, map[string]any{
		"action": "auth.finish", "id": "abcdefabcdef",
		"callback": "http://127.0.0.1:51507/?state=x&code=y",
	})
	if reply.OK || reply.Error == nil || !strings.Contains(reply.Error.Message, "还没有正在进行的登录") {
		t.Fatalf("finish without a started login = %+v", reply)
	}
}

func TestFinishAuthRefusesAnAddressFromAnotherLogin(t *testing.T) {
	host := newHost(t)
	accountID := saveBrowserAccount(t, host)
	startPending(t, host, accountID, time.Now())
	reply, _ := invoke(t, host, map[string]any{
		"action": "auth.finish", "id": accountID,
		"callback": "http://127.0.0.1:51507/?state=another&code=abc",
	})
	if reply.OK || reply.Error == nil || !strings.Contains(reply.Error.Message, "没有对上") {
		t.Fatalf("finish = %+v", reply)
	}
	if _, kept := host.files[pendingKey]; !kept {
		t.Error("a refused finish dropped the pending login")
	}
}

func TestFinishAuthRefusesAnExpiredLogin(t *testing.T) {
	host := newHost(t)
	accountID := saveBrowserAccount(t, host)
	startPending(t, host, accountID, time.Now().Add(-pendingLife-time.Minute))
	reply, _ := invoke(t, host, map[string]any{
		"action": "auth.finish", "id": accountID,
		"callback": "http://127.0.0.1:51507/?state=the-one&code=abc",
	})
	if reply.OK || reply.Error == nil || !strings.Contains(reply.Error.Message, "已经过期") {
		t.Fatalf("finish = %+v", reply)
	}
	if _, kept := host.files[pendingKey]; kept {
		t.Error("an expired login stayed in storage")
	}
}

// --- search ---------------------------------------------------------------

type fakeSearcher struct {
	hits    []uint32
	term    string
	fetched []uint32
	preview int
	from    string
}

func (f *fakeSearcher) Search(_ context.Context, term string) ([]uint32, error) {
	f.term = term
	return append([]uint32(nil), f.hits...), nil
}

func (f *fakeSearcher) FetchSummaries(_ context.Context, uids []uint32, preview int) ([]imap.Record, error) {
	f.fetched = append([]uint32(nil), uids...)
	f.preview = preview
	from := f.from
	if from == "" {
		from = "billing@racknerd.example"
	}
	out := make([]imap.Record, 0, len(uids))
	for _, uid := range uids {
		out = append(out, imap.Record{UID: uid, Header: []byte(
			"From: RackNerd <" + from + ">\r\n" +
				"Subject: Payment " + strconv.FormatUint(uint64(uid), 10) + "\r\n" +
				"Date: Fri, 27 Nov 2026 10:00:00 +0800\r\n\r\n")})
	}
	return out, nil
}

func TestSearchReadsTheNewestHitsOfOneMailbox(t *testing.T) {
	searcher := &fakeSearcher{}
	for uid := uint32(1); uid <= 80; uid++ {
		searcher.hits = append(searcher.hits, uid)
	}
	views, err := searchMailbox(context.Background(), searcher, "racknerd", 512, 50)
	if err != nil {
		t.Fatalf("searchMailbox: %v", err)
	}
	if searcher.term != "racknerd" || searcher.preview != 512 {
		t.Fatalf("term = %q, preview = %d", searcher.term, searcher.preview)
	}
	// Only the newest hits are read; the nine oldest stay on the server.
	if len(searcher.fetched) != 50 || searcher.fetched[0] != 31 || searcher.fetched[49] != 80 {
		t.Fatalf("fetched = %v", searcher.fetched)
	}
	if len(views) != 50 || views[0].UID != 80 || views[49].UID != 31 {
		t.Fatalf("views = %d, first %d, last %d", len(views), views[0].UID, views[len(views)-1].UID)
	}
	if views[0].From.Address != "billing@racknerd.example" || views[0].Subject != "Payment 80" {
		t.Fatalf("first view = %+v", views[0])
	}
}

func TestScopedAccountsNarrowsTheSearchToOneMailbox(t *testing.T) {
	accounts := []store.Account{{ID: "aaa"}, {ID: "bbb"}}
	if all := scopedAccounts(accounts, ""); len(all) != 2 {
		t.Fatalf("an unscoped search covers %d mailboxes", len(all))
	}
	one := scopedAccounts(accounts, "bbb")
	if len(one) != 1 || one[0].ID != "bbb" {
		t.Fatalf("scoped = %+v", one)
	}
	// An id the account list no longer holds asks nobody rather than
	// widening back to every mailbox.
	if none := scopedAccounts(accounts, "gone"); len(none) != 0 {
		t.Fatalf("a stale scope asked %+v", none)
	}
}

func TestCleanSearchTerm(t *testing.T) {
	if query, err := cleanSearchTerm("  racknerd  "); err != nil || query != "racknerd" {
		t.Fatalf("trimmed = %q, %v", query, err)
	}
	if _, err := cleanSearchTerm("账单"); err != nil {
		t.Fatalf("a Chinese term was refused: %v", err)
	}
	if _, err := cleanSearchTerm("   "); err == nil {
		t.Fatal("an empty term was accepted")
	}
	if _, err := cleanSearchTerm("bad\nterm"); err == nil {
		t.Fatal("a control character was accepted")
	}
	if _, err := cleanSearchTerm(strings.Repeat("信", 129)); err == nil {
		t.Fatal("a term past the line budget was accepted")
	}
}
