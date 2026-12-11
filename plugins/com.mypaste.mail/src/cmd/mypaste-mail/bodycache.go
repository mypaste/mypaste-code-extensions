// Body cache: the letters this reader has already opened, kept in the
// extension's private storage so opening one again costs no server round
// trip. One document per letter, named for the mailbox generation it was read
// in, so a UIDVALIDITY change or an expired lifetime turns a hit into a miss
// without reading any content.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"time"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/hook"
)

const (
	bodyCachePrefix = "bodies/"
	// bodyCacheEntries and bodyCacheBytes bound the copies a reader may keep.
	// The host gives the package 50 MiB; windows, accounts and marks are small,
	// and 32 MiB of bodies leaves room for them and for the 8 MiB item ceiling.
	bodyCacheEntries = 600
	bodyCacheBytes   = 32 << 20
)

// bodyKeyPattern splits one cache file name. A key this pattern does not
// match belongs to another document and is never touched by the sweeps.
var bodyKeyPattern = regexp.MustCompile(`^bodies/([a-f0-9]{12})/([0-9]+)-([0-9]+)-([0-9]+)\.json$`)

// cachedBody is one stored letter: when it was read, which mailbox generation
// it was read in, and the answer the reader rendered.
type cachedBody struct {
	SavedAt     int64    `json:"savedAt"`
	UIDValidity uint32   `json:"uidValidity"`
	View        bodyView `json:"view"`
}

// bodyEntry is one cache file as the directory listing describes it. The name
// carries everything a sweep needs — account, letter, generation and age — so
// trimming or expiring never has to read the letters themselves.
type bodyEntry struct {
	Key      string
	Account  string
	UID      uint32
	Validity uint32
	SavedAt  int64
	Size     int64
}

// bodyStorage is the part of the host client the cache uses.
type bodyStorage interface {
	Read(ctx context.Context, key string) ([]byte, bool, error)
	Write(ctx context.Context, key string, data []byte) error
	Delete(ctx context.Context, key string) error
	List(ctx context.Context) (hook.StorageList, error)
}

func bodyTTL(days int) time.Duration {
	return time.Duration(days) * 24 * time.Hour
}

func bodyKey(accountID string, uid, validity uint32, savedAt int64) string {
	return fmt.Sprintf("%s%s/%d-%d-%d.json", bodyCachePrefix, accountID, uid, validity, savedAt)
}

func parseBodyKey(key string) (bodyEntry, bool) {
	match := bodyKeyPattern.FindStringSubmatch(key)
	if match == nil {
		return bodyEntry{}, false
	}
	uid, err := strconv.ParseUint(match[2], 10, 32)
	if err != nil {
		return bodyEntry{}, false
	}
	validity, err := strconv.ParseUint(match[3], 10, 32)
	if err != nil {
		return bodyEntry{}, false
	}
	savedAt, err := strconv.ParseInt(match[4], 10, 64)
	if err != nil {
		return bodyEntry{}, false
	}
	return bodyEntry{Key: key, Account: match[1], UID: uint32(uid),
		Validity: uint32(validity), SavedAt: savedAt}, true
}

// bodyEntries splits a storage listing into cache files, filling in sizes.
func bodyEntries(listed []hook.StorageEntry) []bodyEntry {
	entries := make([]bodyEntry, 0, len(listed))
	for _, listedEntry := range listed {
		entry, ok := parseBodyKey(listedEntry.Key)
		if !ok {
			continue
		}
		entry.Size = listedEntry.Size
		entries = append(entries, entry)
	}
	return entries
}

// loadCachedBody answers one open from the cache. A hit is a file of the same
// mailbox generation whose lifetime has not passed; an entry past its lifetime
// is deleted on the way, so a reader who lowers the term sees it take effect
// on the next open.
func loadCachedBody(ctx context.Context, storage bodyStorage,
	accountID string, uid, validity uint32, ttl time.Duration, now time.Time) (*bodyView, int64, bool) {
	listed, err := storage.List(ctx)
	if err != nil {
		return nil, 0, false
	}
	entries := bodyEntries(listed.Entries)
	best := bodyEntry{}
	found := false
	for _, entry := range entries {
		if entry.Account != accountID || entry.UID != uid {
			continue
		}
		if now.Sub(time.Unix(entry.SavedAt, 0)) >= ttl {
			_ = storage.Delete(ctx, entry.Key)
			continue
		}
		if entry.Validity != validity {
			continue
		}
		if !found || entry.SavedAt > best.SavedAt {
			best = entry
			found = true
		}
	}
	if !found {
		return nil, 0, false
	}
	raw, present, err := storage.Read(ctx, best.Key)
	if err != nil || !present {
		return nil, 0, false
	}
	var cached cachedBody
	if err := json.Unmarshal(raw, &cached); err != nil {
		_ = storage.Delete(ctx, best.Key)
		return nil, 0, false
	}
	if cached.View.UID != uid || cached.UIDValidity != validity {
		return nil, 0, false
	}
	return &cached.View, best.SavedAt, true
}

// saveCachedBody stores one opened letter and then keeps the cache within its
// bounds. Old copies of the same letter are removed first, so a letter read
// again after a refresh has one document, not several. Failures cost a
// refetch later and never fail the open.
func saveCachedBody(ctx context.Context, storage bodyStorage,
	accountID string, uid, validity uint32, view *bodyView, ttl time.Duration, now time.Time) error {
	if view == nil || validity == 0 {
		return nil
	}
	raw, err := json.Marshal(cachedBody{SavedAt: now.Unix(), UIDValidity: validity, View: *view})
	if err != nil {
		return err
	}
	listed, err := storage.List(ctx)
	if err != nil {
		// Without the listing the old copy cannot be named, but writing the
		// new one still makes the open quick next time.
		return storage.Write(ctx, bodyKey(accountID, uid, validity, now.Unix()), raw)
	}
	entries := bodyEntries(listed.Entries)
	for _, entry := range entries {
		if entry.Account == accountID && entry.UID == uid {
			_ = storage.Delete(ctx, entry.Key)
		}
	}
	key := bodyKey(accountID, uid, validity, now.Unix())
	if err := storage.Write(ctx, key, raw); err != nil {
		return err
	}
	entries = append(entries, bodyEntry{Key: key, Account: accountID, UID: uid,
		Validity: validity, SavedAt: now.Unix(), Size: int64(len(raw))})
	sweepBodies(ctx, storage, entries, ttl, now)
	return nil
}

// sweepBodies drops expired documents and then the oldest ones until the
// cache fits its count and byte bounds. It runs after a save and when the
// preference changes; entries is the listing taken before the new document
// was written.
func sweepBodies(ctx context.Context, storage bodyStorage, entries []bodyEntry,
	ttl time.Duration, now time.Time) {
	live := make([]bodyEntry, 0, len(entries))
	var bytes int64
	for _, entry := range entries {
		if now.Sub(time.Unix(entry.SavedAt, 0)) >= ttl {
			_ = storage.Delete(ctx, entry.Key)
			continue
		}
		live = append(live, entry)
		bytes += entry.Size
	}
	if len(live) <= bodyCacheEntries && bytes <= bodyCacheBytes {
		return
	}
	sort.Slice(live, func(left, right int) bool { return live[left].SavedAt < live[right].SavedAt })
	count := len(live)
	for _, entry := range live {
		if count <= bodyCacheEntries && bytes <= bodyCacheBytes {
			break
		}
		if storage.Delete(ctx, entry.Key) != nil {
			continue
		}
		count--
		bytes -= entry.Size
	}
}

// purgeBodies deletes every cached letter of one mailbox, or of every mailbox
// when accountID is empty. Removing an account and switching the cache off
// both leave nothing behind.
func purgeBodies(ctx context.Context, storage bodyStorage, accountID string) {
	listed, err := storage.List(ctx)
	if err != nil {
		return
	}
	for _, entry := range bodyEntries(listed.Entries) {
		if accountID == "" || entry.Account == accountID {
			_ = storage.Delete(ctx, entry.Key)
		}
	}
}
