package imap

import "testing"

func TestDecodeMailbox(t *testing.T) {
	cases := map[string]string{
		"INBOX":                           "INBOX",
		"[Gmail]/Sent Mail":               "[Gmail]/Sent Mail",
		"&XfJT0ZAB-":                      "已发送",
		"&U,BTFw-":                        "台北",
		"~peter/mail/&U,BTFw-/&ZeVnLIqe-": "~peter/mail/台北/日本語",
		"a&-b":                            "a&b",
		"&ZeVnLIqe- trash":                "日本語 trash",
		// A broken sequence stays exactly as the server sent it.
		"&%%%-": "&%%%-",
	}
	for raw, want := range cases {
		if got := DecodeMailbox(raw); got != want {
			t.Errorf("DecodeMailbox(%q) = %q, want %q", raw, got, want)
		}
	}
}
