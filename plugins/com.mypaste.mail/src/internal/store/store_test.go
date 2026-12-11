package store

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/translate"
)

func TestNormalizeAccountFillsDefaults(t *testing.T) {
	account, err := NormalizeAccount(Account{Address: "Someone@Example.com", Host: "IMAP.Gmail.com"})
	if err != nil {
		t.Fatalf("NormalizeAccount: %v", err)
	}
	if account.Port != 993 || account.Host != "imap.gmail.com" {
		t.Errorf("host/port = %s:%d", account.Host, account.Port)
	}
	if account.Username != "Someone@Example.com" {
		t.Errorf("username = %q", account.Username)
	}
	if account.Provider != "custom" {
		t.Errorf("provider = %q", account.Provider)
	}
	if len(account.ID) != 12 {
		t.Errorf("id = %q", account.ID)
	}
}

func TestNormalizeAccountRejectsBadInput(t *testing.T) {
	cases := []Account{
		{Address: "", Host: "imap.example.com"},
		{Address: "not an address", Host: "imap.example.com"},
		{Address: "a@example.com", Host: "imap example.com"},
		{Address: "a@example.com", Host: "imap.example.com", Port: 70000},
		{Address: "a@example.com", Host: "imap.example.com", Password: string(bytes.Repeat([]byte("x"), MaxPasswordBytes+1))},
	}
	for _, candidate := range cases {
		if _, err := NormalizeAccount(candidate); err == nil {
			t.Errorf("accepted %+v", candidate)
		}
	}
}

func TestAnAppPasswordLosesTheSpacesItWasShownWith(t *testing.T) {
	account, err := NormalizeAccount(Account{
		Address: "writer@example.com", Host: "imap.gmail.com", Provider: "gmail",
		Password: strings.Join([]string{"abcdefgh", "ijklmnop"}, " "),
	})
	if err != nil {
		t.Fatalf("NormalizeAccount: %v", err)
	}
	if account.Password != "abcdefghijklmnop" {
		t.Errorf("password kept its grouping: %q", account.Password)
	}
	// A custom server owns its password, spaces and all.
	custom, err := NormalizeAccount(Account{
		Address: "a@example.com", Host: "imap.example.com",
		Password: "two words",
	})
	if err != nil {
		t.Fatalf("NormalizeAccount: %v", err)
	}
	if custom.Password != "two words" {
		t.Errorf("a custom password was rewritten: %q", custom.Password)
	}
}

func TestAccountIDIsStableAndDistinct(t *testing.T) {
	first := AccountID("imap.qq.com", "writer@example.com")
	if first != AccountID(" IMAP.QQ.COM ", " writer@example.com ") {
		t.Error("ID changed with case or space")
	}
	if first == AccountID("imap.qq.com", "reader@example.com") {
		t.Error("different mailboxes share an ID")
	}
}

func TestViewsNeverCarryThePassword(t *testing.T) {
	views := Views([]Account{{
		ID: "abcdefabcdef", Address: "a@example.com", Host: "imap.example.com",
		Port: 993, Username: "a@example.com", Password: "app-password",
	}})
	encoded, err := json.Marshal(views)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if bytes.Contains(encoded, []byte("app-password")) {
		t.Errorf("password leaked: %s", encoded)
	}
	if !views[0].HasPassword {
		t.Error("HasPassword should be true")
	}
}

func TestPrefsDefaultsAndBounds(t *testing.T) {
	prefs, err := DecodePrefs(nil)
	if err != nil || prefs != DefaultPrefs() {
		t.Fatalf("defaults = %+v, %v", prefs, err)
	}
	raw, err := EncodePrefs(Prefs{Limit: 20, MarkSeen: false, Preview: true, SyncEvery: 30})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodePrefs(raw)
	if err != nil || decoded.Limit != 20 || decoded.MarkSeen || decoded.SyncEvery != 30 {
		t.Fatalf("round trip = %+v, %v", decoded, err)
	}
	if off, err := DecodePrefs([]byte(`{"syncEvery": 0}`)); err != nil || off.SyncEvery != 0 {
		t.Errorf("automatic fetch off = %+v, %v", off, err)
	}
	if _, err := NormalizePrefs(Prefs{Limit: 40, SyncEvery: 7}); err == nil {
		t.Error("accepted an interval outside the closed set")
	}
	if _, err := NormalizePrefs(Prefs{Limit: MinLimit - 1}); err == nil {
		t.Error("accepted a limit below the floor")
	}
	if _, err := NormalizePrefs(Prefs{Limit: MaxLimit + 1}); err == nil {
		t.Error("accepted a limit above the ceiling")
	}
	partial, err := DecodePrefs([]byte(`{"limit": 25}`))
	if err != nil || partial.Limit != 25 || !partial.MarkSeen || partial.SyncEvery != DefaultSyncEvery {
		t.Errorf("partial document = %+v, %v", partial, err)
	}
	cache, err := DecodePrefs([]byte(`{"bodyCacheDays": 7}`))
	if err != nil || cache.BodyCacheDays != 7 {
		t.Errorf("body cache term = %+v, %v", cache, err)
	}
	// A document from before the cache existed gets the default term, and a
	// term outside the closed set is refused like the fetch intervals.
	if DefaultPrefs().BodyCacheDays != DefaultBodyCacheDays {
		t.Errorf("default body cache term = %d", DefaultPrefs().BodyCacheDays)
	}
	if _, err := NormalizePrefs(Prefs{Limit: 40, SyncEvery: 15,
		BodyCacheDays: 45}); err == nil {
		t.Error("accepted a body cache term outside the closed set")
	}
}

func TestLocalValidation(t *testing.T) {
	key := Key("abcdefabcdef", 42)
	if key != "abcdefabcdef|42" {
		t.Fatalf("key = %q", key)
	}
	clean, err := NormalizeLocal(Local{
		Flagged: map[string]bool{key: true, "abcdefabcdef|7": false},
		Snoozed: map[string]int64{key: 1_800_000_000_000},
		ReadAt:  map[string]int64{key: 1_800_000_123_000},
	})
	if err != nil {
		t.Fatalf("NormalizeLocal: %v", err)
	}
	if len(clean.Flagged) != 1 || !clean.Flagged[key] {
		t.Errorf("flagged = %+v", clean.Flagged)
	}
	if clean.Snoozed[key] != 1_800_000_000_000 {
		t.Errorf("snoozed = %+v", clean.Snoozed)
	}
	if clean.ReadAt[key] != 1_800_000_123_000 {
		t.Errorf("readAt = %+v", clean.ReadAt)
	}
	bad := []Local{
		{Flagged: map[string]bool{"nope": true}},
		{Flagged: map[string]bool{"ABCDEFABCDEF|1": true}},
		{Flagged: map[string]bool{"abcdefabcdef|0": true}},
		{Snoozed: map[string]int64{key: 12}},
		{ReadAt: map[string]int64{"nope": 1_800_000_000_000}},
		{ReadAt: map[string]int64{key: 12}},
	}
	for _, candidate := range bad {
		if _, err := NormalizeLocal(candidate); err == nil {
			t.Errorf("accepted %+v", candidate)
		}
	}
}

func TestLocalRoundTrip(t *testing.T) {
	key := Key("abcdefabcdef", 9)
	raw, err := EncodeLocal(Local{
		Flagged: map[string]bool{key: true},
		Snoozed: map[string]int64{key: 1_900_000_000_000},
		ReadAt:  map[string]int64{key: 1_900_000_456_000},
	})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodeLocal(raw)
	if err != nil || !decoded.Flagged[key] || decoded.Snoozed[key] != 1_900_000_000_000 ||
		decoded.ReadAt[key] != 1_900_000_456_000 {
		t.Fatalf("round trip = %+v, %v", decoded, err)
	}
	// A document written before 今天已读 has no readAt map at all.
	old, err := DecodeLocal([]byte(`{"flagged":{},"snoozed":{}}`))
	if err != nil || old.ReadAt == nil {
		t.Fatalf("old document = %+v, %v", old, err)
	}
}

func TestSwitchChordIsCanonical(t *testing.T) {
	cases := map[string]string{
		"meta+p":        "meta+p",
		" Meta + P ":    "meta+p",
		"shift+meta+k":  "meta+shift+k",
		"ctrl+alt+1":    "ctrl+alt+1",
		"alt+ctrl+meta": "", // no key at the end
		"":              "",
	}
	for input, want := range cases {
		got, err := NormalizeChord(input)
		if input == "alt+ctrl+meta" {
			if err == nil {
				t.Errorf("%q was accepted as %q", input, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("NormalizeChord(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, bad := range []string{"p", "shift+p", "meta+pp", "meta+f1", "cmd+p",
		"meta+meta+p", "meta++p"} {
		if chord, err := NormalizeChord(bad); err == nil {
			t.Errorf("accepted %q as %q", bad, chord)
		}
	}
}

func TestPrefsCarryTheTranslationService(t *testing.T) {
	prefs := DefaultPrefs()
	if prefs.TranslateService != translate.DefaultService {
		t.Fatalf("default service = %q", prefs.TranslateService)
	}
	raw, err := EncodePrefs(Prefs{Limit: 40, MarkSeen: true, Preview: true,
		SyncEvery: 15, TranslateService: "mymemory"})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodePrefs(raw)
	if err != nil || decoded.TranslateService != "mymemory" {
		t.Fatalf("round trip service = %q, %v", decoded.TranslateService, err)
	}
	// A name the runtime does not offer — including one written by an older
	// version — falls back to the default instead of failing the load.
	unknown, err := DecodePrefs([]byte(`{"translateService": "deepl"}`))
	if err != nil || unknown.TranslateService != translate.DefaultService {
		t.Errorf("unknown service = %q, %v", unknown.TranslateService, err)
	}
	// The 1.1.9 boolean is gone; a stored document carrying it still loads.
	old, err := DecodePrefs([]byte(`{"translate": true}`))
	if err != nil || old.TranslateService != translate.DefaultService {
		t.Errorf("old document = %q, %v", old.TranslateService, err)
	}
}

func TestPrefsCarryTheLastMailbox(t *testing.T) {
	id := AccountID("imap.gmail.com", "writer@example.com")
	raw, err := EncodePrefs(Prefs{Limit: 40, MarkSeen: true, Preview: true,
		SyncEvery: 15, ActiveAccount: id})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodePrefs(raw)
	if err != nil || decoded.ActiveAccount != id {
		t.Fatalf("round trip mailbox = %q, %v", decoded.ActiveAccount, err)
	}
	// A value that is not an account id names no mailbox, so it is dropped and
	// the window opens on the first account instead of an unusable memory.
	bad, err := DecodePrefs([]byte(`{"activeAccount": "../../elsewhere"}`))
	if err != nil || bad.ActiveAccount != "" {
		t.Errorf("bad mailbox = %q, %v", bad.ActiveAccount, err)
	}
	// A stored document written before this key existed still loads.
	old, err := DecodePrefs([]byte(`{"limit": 25}`))
	if err != nil || old.ActiveAccount != "" {
		t.Errorf("old document = %q, %v", old.ActiveAccount, err)
	}
}

func TestPrefsCarryTheSwitchChord(t *testing.T) {
	prefs := DefaultPrefs()
	if prefs.SwitchChord != DefaultSwitchChord {
		t.Fatalf("default chord = %q", prefs.SwitchChord)
	}
	raw, err := EncodePrefs(Prefs{Limit: 40, MarkSeen: true, Preview: true,
		SyncEvery: 15, SwitchChord: "Shift+Meta+K"})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodePrefs(raw)
	if err != nil || decoded.SwitchChord != "meta+shift+k" {
		t.Fatalf("round trip chord = %q, %v", decoded.SwitchChord, err)
	}
	partial, err := DecodePrefs([]byte(`{"limit": 30}`))
	if err != nil || partial.SwitchChord != DefaultSwitchChord {
		t.Errorf("partial document chord = %q, %v", partial.SwitchChord, err)
	}
	off, err := DecodePrefs([]byte(`{"switchChord": ""}`))
	if err != nil || off.SwitchChord != "" {
		t.Errorf("switched-off chord = %q, %v", off.SwitchChord, err)
	}
	if _, err := NormalizePrefs(Prefs{Limit: 40, SyncEvery: 15, SwitchChord: "shift+p"}); err == nil {
		t.Error("accepted a chord without a primary modifier")
	}
}
