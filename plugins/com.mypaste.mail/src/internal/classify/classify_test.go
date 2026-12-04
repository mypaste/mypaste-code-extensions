package classify

import (
	"testing"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/mailparse"
)

func TestNotice(t *testing.T) {
	cases := []struct {
		from    string
		subject string
		want    bool
	}{
		{"no-reply@accounts.example.com", "欢迎回来", true},
		{"hello@shop.example.com", "你的验证码是 482913", true},
		{"billing@example.com", "Monthly statement", true},
		{"friend@example.com", "Your order of books", true},
		{"friend@example.com", "周末一起吃饭吗", false},
		{"team@studio.example.com", "关于那份稿件", false},
		{"", "", false},
	}
	for _, item := range cases {
		from := mailparse.Address{Address: item.from}
		if got := Notice(from, item.subject); got != item.want {
			t.Errorf("Notice(%q, %q) = %v, want %v", item.from, item.subject, got, item.want)
		}
	}
}
