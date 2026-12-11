package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/hook"
	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/mailparse"
)

// memoryStorage stands in for the host's private-storage service.
type memoryStorage struct {
	files map[string][]byte
}

func newMemoryStorage() *memoryStorage {
	return &memoryStorage{files: map[string][]byte{}}
}

func (s *memoryStorage) Read(_ context.Context, key string) ([]byte, bool, error) {
	raw, ok := s.files[key]
	return raw, ok, nil
}

func (s *memoryStorage) Write(_ context.Context, key string, data []byte) error {
	s.files[key] = append([]byte(nil), data...)
	return nil
}

func (s *memoryStorage) Delete(_ context.Context, key string) error {
	delete(s.files, key)
	return nil
}

func (s *memoryStorage) List(context.Context) (hook.StorageList, error) {
	list := hook.StorageList{Entries: []hook.StorageEntry{}}
	for key, raw := range s.files {
		list.Entries = append(list.Entries, hook.StorageEntry{Key: key, Size: int64(len(raw))})
		list.Used += int64(len(raw))
	}
	return list, nil
}

func testBodyView(uid uint32) *bodyView {
	return &bodyView{UID: uid, Subject: "Invoice", Seen: true,
		Body: mailparse.Body{Text: "hello"}}
}

func TestCachedBodyRoundTrip(t *testing.T) {
	storage := newMemoryStorage()
	now := time.Unix(1_700_000_000, 0)
	if err := saveCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 7, 42,
		testBodyView(7), bodyTTL(30), now); err != nil {
		t.Fatal(err)
	}
	view, savedAt, ok := loadCachedBody(context.Background(), storage, "aaaaaaaaaaaa",
		7, 42, bodyTTL(30), now.Add(time.Hour))
	if !ok || view == nil || view.Subject != "Invoice" || savedAt != now.Unix() {
		t.Fatalf("miss on a fresh copy: ok=%v savedAt=%d view=%+v", ok, savedAt, view)
	}
}

func TestCachedBodyExpiresAndIsDeleted(t *testing.T) {
	storage := newMemoryStorage()
	now := time.Unix(1_700_000_000, 0)
	_ = saveCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 7, 42,
		testBodyView(7), bodyTTL(7), now)
	_, _, ok := loadCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 7, 42,
		bodyTTL(7), now.Add(7*24*time.Hour))
	if ok {
		t.Fatal("a copy past its lifetime was served")
	}
	if len(storage.files) != 0 {
		t.Fatalf("an expired copy stayed on disk: %v", storage.files)
	}
}

func TestCachedBodyMissesAnotherMailboxGeneration(t *testing.T) {
	storage := newMemoryStorage()
	now := time.Unix(1_700_000_000, 0)
	_ = saveCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 7, 42,
		testBodyView(7), bodyTTL(30), now)
	_, _, ok := loadCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 7, 43,
		bodyTTL(30), now)
	if ok {
		t.Fatal("a copy from another UIDVALIDITY was served")
	}
}

func TestCachedBodyMissesAnotherMailbox(t *testing.T) {
	storage := newMemoryStorage()
	now := time.Unix(1_700_000_000, 0)
	_ = saveCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 7, 42,
		testBodyView(7), bodyTTL(30), now)
	_, _, ok := loadCachedBody(context.Background(), storage, "bbbbbbbbbbbb", 7, 42,
		bodyTTL(30), now)
	if ok {
		t.Fatal("one mailbox's copy answered another mailbox")
	}
}

func TestSaveKeepsOneCopyPerLetter(t *testing.T) {
	storage := newMemoryStorage()
	now := time.Unix(1_700_000_000, 0)
	_ = saveCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 7, 42,
		testBodyView(7), bodyTTL(30), now)
	_ = saveCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 7, 42,
		testBodyView(7), bodyTTL(30), now.Add(time.Minute))
	copies := 0
	for key := range storage.files {
		if _, ok := parseBodyKey(key); ok {
			copies++
		}
	}
	if copies != 1 {
		t.Fatalf("kept %d copies of one letter", copies)
	}
}

func TestSweepTrimsTheOldestBeyondTheLimit(t *testing.T) {
	storage := newMemoryStorage()
	now := time.Unix(1_700_000_000, 0)
	entries := make([]bodyEntry, 0, bodyCacheEntries+5)
	for index := 0; index < bodyCacheEntries+5; index++ {
		key := bodyKey("aaaaaaaaaaaa", uint32(index+1), 42, now.Unix()-int64(index))
		_ = storage.Write(context.Background(), key, []byte("{}"))
		entry, _ := parseBodyKey(key)
		entry.Size = 2
		entries = append(entries, entry)
	}
	// Two documents belong to no cache and must survive the sweep.
	_ = storage.Write(context.Background(), "accounts.json", []byte(`[]`))
	sweepBodies(context.Background(), storage, entries, bodyTTL(30), now)
	cached := 0
	for key := range storage.files {
		if _, ok := parseBodyKey(key); ok {
			cached++
		}
	}
	if cached != bodyCacheEntries {
		t.Fatalf("kept %d cache files, want %d", cached, bodyCacheEntries)
	}
	if _, ok := storage.files["accounts.json"]; !ok {
		t.Fatal("the sweep deleted a document that is not a cached body")
	}
}

func TestPurgeBodiesKeepsOtherMailboxes(t *testing.T) {
	storage := newMemoryStorage()
	now := time.Unix(1_700_000_000, 0)
	_ = saveCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 1, 42,
		testBodyView(1), bodyTTL(30), now)
	_ = saveCachedBody(context.Background(), storage, "bbbbbbbbbbbb", 2, 42,
		testBodyView(2), bodyTTL(30), now)
	purgeBodies(context.Background(), storage, "aaaaaaaaaaaa")
	_, _, first := loadCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 1, 42,
		bodyTTL(30), now)
	_, _, other := loadCachedBody(context.Background(), storage, "bbbbbbbbbbbb", 2, 42,
		bodyTTL(30), now)
	if first || !other {
		t.Fatalf("purge kept the wrong mailbox: removed=%v kept=%v", first, other)
	}
}

func TestBodyKeyParsing(t *testing.T) {
	key := bodyKey("aaaaaaaaaaaa", 12, 34, 1_700_000_000)
	entry, ok := parseBodyKey(key)
	if !ok || entry.Account != "aaaaaaaaaaaa" || entry.UID != 12 ||
		entry.Validity != 34 || entry.SavedAt != 1_700_000_000 {
		t.Fatalf("parsed %q as %+v", key, entry)
	}
	for _, bad := range []string{"bodies/aaaaaaaaaaaa/12-34.json", "accounts.json",
		"bodies/aaaaaaaaaaaa/12-34-x.json", "bodies/ZZZZZZZZZZZZ/12-34-56.json"} {
		if _, ok := parseBodyKey(bad); ok {
			t.Fatalf("%q parsed as a cache file", bad)
		}
	}
}

func TestCachedDocumentCarriesTheView(t *testing.T) {
	storage := newMemoryStorage()
	now := time.Unix(1_700_000_000, 0)
	view := &bodyView{UID: 3, Subject: "发票", Seen: true, Note: "note",
		Body: mailparse.Body{Text: "正文"}}
	_ = saveCachedBody(context.Background(), storage, "aaaaaaaaaaaa", 3, 9, view,
		bodyTTL(30), now)
	var key string
	for candidate := range storage.files {
		if _, ok := parseBodyKey(candidate); ok {
			key = candidate
		}
	}
	var stored cachedBody
	if err := json.Unmarshal(storage.files[key], &stored); err != nil {
		t.Fatal(err)
	}
	if stored.UIDValidity != 9 || stored.View.Subject != "发票" ||
		stored.View.Body.Text != "正文" || stored.SavedAt != now.Unix() {
		t.Fatalf("stored %+v", stored)
	}
	if fmt.Sprint(stored.SavedAt) != fmt.Sprint(now.Unix()) {
		t.Fatal("saved time lost")
	}
}
