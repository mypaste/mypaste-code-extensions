// The list cache is the fourth document this package owns: one window of the
// inbox per account, kept between fetches so a sync can ask the server only
// for what has arrived since last time. It holds exactly what the list shows —
// sender, subject, date, size, flags and the snippet — and never a body, so a
// cached reader never carries more mail text on disk than it already drew on
// screen.

package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	// MaxCacheMessages bounds one account's cached window. The page shows at
	// most MaxLimit entries; twice that leaves room for a raised limit
	// without a second document.
	MaxCacheMessages = 2 * MaxLimit
	// MaxCacheBytes bounds the whole cache document.
	MaxCacheBytes = 512 << 10
	// Field bounds keep one odd header from growing the document.
	maxSubjectBytes = 1024
	maxNameBytes    = 256
	maxPreviewBytes = 4096
)

// Message is one list entry as it is cached: the fields the list draws and
// nothing else.
type Message struct {
	UID     uint32 `json:"uid"`
	From    string `json:"from,omitempty"`
	Sender  string `json:"sender,omitempty"`
	Subject string `json:"subject"`
	Date    string `json:"date,omitempty"`
	Size    int    `json:"size,omitempty"`
	Seen    bool   `json:"seen"`
	Notice  bool   `json:"notice"`
	Preview string `json:"preview,omitempty"`
}

// Cache is one account's window of the inbox as of the last fetch. UIDValidity
// is the mailbox generation the window belongs to: when the server changes it,
// every UID in the window means something else and the window is refetched.
// High is the largest UID the runtime has looked at, so a later fetch can ask
// for the range above it.
type Cache struct {
	UIDValidity uint32 `json:"uidValidity"`
	High        uint32 `json:"high"`
	SyncedAt    string `json:"syncedAt,omitempty"`
	// Extra counts the older rows the person loaded by scrolling past the
	// configured window. A sync keeps the configured limit plus these rows, so
	// paging is not thrown away by the next refresh; a fresh window resets it.
	Extra int `json:"extra,omitempty"`
	// Total is how many messages the inbox held when it was last selected —
	// the number the list band already shows. The window is a slice of those,
	// so the statistics page can report the mailbox's real size without a new
	// fetch, and without pretending the window is the whole inbox.
	Total    int       `json:"total,omitempty"`
	Messages []Message `json:"messages"`
}

// EmptyCache is a window that has never been filled.
func EmptyCache() Cache {
	return Cache{Messages: []Message{}}
}

// DecodeCaches reads the stored windows. A missing document is an empty map.
func DecodeCaches(raw []byte) (map[string]Cache, error) {
	caches := map[string]Cache{}
	if len(raw) == 0 {
		return caches, nil
	}
	var decoded map[string]Cache
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, errors.New("收取缓存无法读取")
	}
	for id, cache := range decoded {
		if !accountIDPattern.MatchString(id) {
			return nil, errors.New("收取缓存的账户键无效")
		}
		clean, err := NormalizeCache(cache)
		if err != nil {
			return nil, fmt.Errorf("收取缓存无效：%w", err)
		}
		caches[id] = clean
	}
	return caches, nil
}

// NormalizeCache validates one window and returns the bounded, deduplicated
// form: newest first, at most MaxCacheMessages entries.
func NormalizeCache(cache Cache) (Cache, error) {
	clean := Cache{UIDValidity: cache.UIDValidity, High: cache.High,
		SyncedAt: strings.TrimSpace(cache.SyncedAt), Extra: cache.Extra,
		Total: cache.Total, Messages: []Message{}}
	if clean.Total < 0 {
		clean.Total = 0
	}
	if clean.Extra < 0 {
		clean.Extra = 0
	}
	if clean.Extra > MaxCacheMessages {
		clean.Extra = MaxCacheMessages
	}
	seen := map[uint32]bool{}
	for _, message := range cache.Messages {
		entry, err := normalizeMessage(message)
		if err != nil {
			return Cache{}, err
		}
		if seen[entry.UID] {
			continue
		}
		seen[entry.UID] = true
		clean.Messages = append(clean.Messages, entry)
		if entry.UID > clean.High {
			clean.High = entry.UID
		}
	}
	sort.SliceStable(clean.Messages, func(left, right int) bool {
		return clean.Messages[left].UID > clean.Messages[right].UID
	})
	if len(clean.Messages) > MaxCacheMessages {
		clean.Messages = clean.Messages[:MaxCacheMessages]
	}
	return clean, nil
}

func normalizeMessage(message Message) (Message, error) {
	if message.UID == 0 {
		return Message{}, errors.New("缓存里的邮件没有 UID")
	}
	clean := Message{
		UID: message.UID, From: strings.TrimSpace(message.From),
		Sender: strings.TrimSpace(message.Sender), Subject: message.Subject,
		Date: strings.TrimSpace(message.Date), Size: message.Size,
		Seen: message.Seen, Notice: message.Notice, Preview: message.Preview,
	}
	if hasControl(clean.From) || hasControl(clean.Sender) {
		return Message{}, errors.New("缓存里的发件人含有不可显示的字符")
	}
	if len(clean.From) > maxNameBytes || len(clean.Sender) > maxNameBytes {
		return Message{}, errors.New("缓存里的发件人过长")
	}
	clean.Subject = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, clean.Subject)
	if hasControl(clean.Subject) || !utf8.ValidString(clean.Subject) {
		return Message{}, errors.New("缓存里的主题含有不可显示的字符")
	}
	if len(clean.Subject) > maxSubjectBytes {
		return Message{}, errors.New("缓存里的主题过长")
	}
	if hasControl(clean.Preview) || !utf8.ValidString(clean.Preview) {
		return Message{}, errors.New("缓存里的摘要含有不可显示的字符")
	}
	if len(clean.Preview) > maxPreviewBytes {
		clean.Preview = clean.Preview[:maxPreviewBytes]
	}
	if clean.Size < 0 {
		return Message{}, errors.New("缓存里的邮件大小无效")
	}
	return clean, nil
}

// EncodeCaches writes the windows, skipping an empty one so removing the last
// account takes its mail list with it.
func EncodeCaches(caches map[string]Cache) ([]byte, error) {
	kept := map[string]Cache{}
	for id, cache := range caches {
		if len(cache.Messages) == 0 {
			continue
		}
		kept[id] = cache
	}
	raw, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxCacheBytes {
		return nil, errors.New("收取缓存过大")
	}
	return raw, nil
}
