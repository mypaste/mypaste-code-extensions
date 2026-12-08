package store

import "testing"

func TestCacheIsNewestFirstAndBounded(t *testing.T) {
	clean, err := NormalizeCache(Cache{
		UIDValidity: 7,
		High:        5,
		Messages: []Message{
			{UID: 3, Subject: "third"},
			{UID: 9, Subject: "ninth"},
			{UID: 9, Subject: "ninth again"},
			{UID: 1, Subject: "first"},
		},
	})
	if err != nil {
		t.Fatalf("NormalizeCache: %v", err)
	}
	if len(clean.Messages) != 3 || clean.Messages[0].UID != 9 || clean.Messages[2].UID != 1 {
		t.Fatalf("messages = %+v", clean.Messages)
	}
	if clean.High != 9 {
		t.Errorf("high = %d, want the newest UID", clean.High)
	}
	many := Cache{UIDValidity: 1}
	for uid := uint32(1); uid <= MaxCacheMessages+20; uid++ {
		many.Messages = append(many.Messages, Message{UID: uid, Subject: "s"})
	}
	capped, err := NormalizeCache(many)
	if err != nil || len(capped.Messages) != MaxCacheMessages {
		t.Fatalf("capped = %d, %v", len(capped.Messages), err)
	}
	if capped.Messages[0].UID != MaxCacheMessages+20 {
		t.Errorf("capped kept %d first", capped.Messages[0].UID)
	}
}

func TestCacheRejectsBadEntries(t *testing.T) {
	for _, bad := range []Cache{
		{Messages: []Message{{UID: 0}}},
		{Messages: []Message{{UID: 1, From: "bad\nname"}}},
		{Messages: []Message{{UID: 1, Subject: "bad\x00subject"}}},
		{Messages: []Message{{UID: 1, Size: -3}}},
	} {
		if _, err := NormalizeCache(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestCachesRoundTripAndEmptyWindowsVanish(t *testing.T) {
	raw, err := EncodeCaches(map[string]Cache{
		"abcdefabcdef": {UIDValidity: 7, High: 12, SyncedAt: "2026-11-26T09:00:00Z",
			Total: 2841, Messages: []Message{{UID: 12, From: "Ada", Sender: "ada@example.com",
				Subject: "Hello", Seen: true, Preview: "Hi"}}},
		"111111111111": {},
	})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	decoded, err := DecodeCaches(raw)
	if err != nil || len(decoded) != 1 {
		t.Fatalf("decoded = %+v, %v", decoded, err)
	}
	window := decoded["abcdefabcdef"]
	if window.UIDValidity != 7 || window.High != 12 || window.Total != 2841 ||
		len(window.Messages) != 1 ||
		!window.Messages[0].Seen || window.Messages[0].Preview != "Hi" {
		t.Fatalf("window = %+v", window)
	}
	if clean, err := NormalizeCache(Cache{Total: -3}); err != nil || clean.Total != 0 {
		t.Errorf("negative total = %d, %v", clean.Total, err)
	}
	if _, err := DecodeCaches([]byte(`{"NOT-AN-ID": {"messages": []}}`)); err == nil {
		t.Error("accepted a bad account key")
	}
	if _, err := DecodeCaches([]byte(`{`)); err == nil {
		t.Error("accepted a broken document")
	}
}
