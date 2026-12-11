package detect

import (
	"math"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestFindEmailsAndPhones(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9." +
		"eyJzdWIiOiIxMjM0NTY3ODkwIn0." +
		"dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"
	cases := []struct {
		name     string
		text     string
		category string
		want     string
	}{
		{"email", "联系 alice@example.com 处理", CategoryEmail, "alice@example.com"},
		{"cn mobile", "电话 13800138000 工作时间", CategoryPhone, "13800138000"},
		{"e164", "国际号码 +8613800138000 可拨打", CategoryPhone, "+8613800138000"},
		{"landline", "座机 010-12345678 转 2", CategoryPhone, "010-12345678"},
		{"card grouped", "卡号 4111 1111 1111 1111", CategoryCard, "4111 1111 1111 1111"},
		{"card luhn", "卡号 5500005555555559", CategoryCard, "5500005555555559"},
		{"resident id", "身份证 11010519491231002X", CategoryID, "11010519491231002X"},
		{"openai key", "key sk-1234567890abcdefghijklmn", CategorySecret, "sk-1234567890abcdefghijklmn"},
		{"github key", "ghp_abcdefghijklmnopqrstuvwxyz0123456789", CategorySecret, "ghp_abcdefghijklmnopqrstuvwxyz0123456789"},
		{"aws key", "AKIAIOSFODNN7EXAMPLE", CategorySecret, "AKIAIOSFODNN7EXAMPLE"},
		{"google key", "AIza" + strings.Repeat("a", 35), CategorySecret, "AIza" + strings.Repeat("a", 35)},
		{"jwt", "Bearer " + jwt + " done", CategorySecret, jwt},
		{"private key", "-----BEGIN RSA PRIVATE KEY-----", CategorySecret, "-----BEGIN RSA PRIVATE KEY-----"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			hits := Find(test.text)
			for _, hit := range hits {
				if hit.Category == test.category &&
					test.text[hit.Start:hit.End] == test.want {
					return
				}
			}
			t.Fatalf("Find(%q) = %#v, want %s %q", test.text, hits, test.category, test.want)
		})
	}
}

func TestFindRejectsInvalidChecksums(t *testing.T) {
	for _, text := range []string{
		"卡号 1234567890123456",    // fails Luhn
		"身份证 110105194912310021", // wrong check digit
	} {
		if hits := Find(text); len(hits) != 0 {
			t.Fatalf("Find(%q) = %#v, want no hits", text, hits)
		}
	}
}

func TestFindAssignmentsPaintsOnlyTheValue(t *testing.T) {
	cases := []struct {
		text string
		want string
	}{
		{"password=hunter2", "hunter2"},
		{"DB_PASSWORD = s3cr3t-value", "s3cr3t-value"},
		{"api_key: abc123", "abc123"},
		{"ACCESS_TOKEN：token-value", "token-value"},
		{"cookie＝session", "session"},
		{`token="a b"`, "a b"},
		{`secret='x y' rest`, "x y"},
	}
	for _, test := range cases {
		var value []string
		for _, hit := range Find(test.text) {
			if hit.Category == CategoryCredential {
				value = append(value, test.text[hit.Start:hit.End])
			}
		}
		if len(value) != 1 || value[0] != test.want {
			t.Fatalf("Find(%q) credential = %#v, want %q", test.text, value, test.want)
		}
	}
}

func TestFindLeavesOrdinarySentencesAlone(t *testing.T) {
	for _, text := range []string{
		"这是普通的一句话，没有敏感信息。",
		"会议在下午 3 点开始，请准时参加。",
		"版本 1.2.3 修复了若干问题。",
		"订单号 123456789012", // below the 13-digit card floor
	} {
		if hits := Find(text); len(hits) != 0 {
			t.Fatalf("Find(%q) = %#v, want no hits", text, hits)
		}
	}
}

func TestDetectUsesOverlappingSpanBoxes(t *testing.T) {
	line := Line{
		Text: "password=hunter2",
		Box:  Box{X: 0, Y: 0, Width: 1, Height: 1},
		Spans: []Span{
			{Text: "password", Start: 0, Box: Box{X: 0, Y: 0.2, Width: 0.4, Height: 0.3}},
			{Text: "hunter2", Start: 7, Box: Box{X: 0.5, Y: 0.2, Width: 0.3, Height: 0.3}},
		},
	}
	result, err := Detect([]Line{line})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Boxes) != 1 {
		t.Fatalf("boxes = %#v, want one value box", result.Boxes)
	}
	got := result.Boxes[0].Box
	want := line.Spans[1].Box
	if !sameBox(got, want) {
		t.Fatalf("box = %#v, want the value span %#v", got, want)
	}
}

func TestDetectFallsBackToLineBoxOnFullWidthSeparator(t *testing.T) {
	text := "password：hunter2"
	line := Line{
		Text:  text,
		Box:   Box{X: 0.1, Y: 0.2, Width: 0.5, Height: 0.1},
		Spans: []Span{{Text: text, Start: 0, Box: Box{X: 0.1, Y: 0.2, Width: 0.5, Height: 0.1}}},
	}
	result, err := Detect([]Line{line})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Boxes) != 1 {
		t.Fatalf("boxes = %#v, want the merged whole-line box", result.Boxes)
	}
	if !sameBox(result.Boxes[0].Box, line.Box) {
		t.Fatalf("box = %#v, want line fallback %#v", result.Boxes[0].Box, line.Box)
	}
}

func TestDetectKeepsDistinctHitsApart(t *testing.T) {
	text := "alice@example.com bob@example.com"
	line := Line{
		Text:  text,
		Box:   Box{Width: 1, Height: 1},
		Spans: spansFor(text),
	}
	result, err := Detect([]Line{line})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Boxes) != 2 {
		t.Fatalf("boxes = %#v, want two distinct email boxes", result.Boxes)
	}
	if result.Summary[CategoryEmail] != 2 {
		t.Fatalf("summary = %#v, want two emails", result.Summary)
	}
}

func TestDetectMergesIdenticalBoxes(t *testing.T) {
	text := "token=sk-1234567890abcdefghijklmn"
	line := Line{
		Text:  text,
		Box:   Box{Width: 1, Height: 1},
		Spans: spansFor(text),
	}
	result, err := Detect([]Line{line})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Boxes) != 1 {
		t.Fatalf("boxes = %#v, want the secret and its assignment merged", result.Boxes)
	}
	if result.Summary[CategoryCredential] != 1 || result.Summary[CategorySecret] != 1 {
		t.Fatalf("summary = %#v, want both categories", result.Summary)
	}
}

func TestDetectRefusesTooManyBoxes(t *testing.T) {
	lines := make([]Line, MaxBoxes+1)
	for index := range lines {
		lines[index] = Line{
			Text:  "alice@example.com",
			Box:   Box{X: float64(index) / float64(len(lines)), Y: 0.5, Width: 0.001, Height: 0.001},
			Spans: nil,
		}
	}
	if _, err := Detect(lines); err == nil {
		t.Fatal("Detect accepted more boxes than the cap")
	}
}

// spansFor mimics the host's split: Unicode whitespace and ASCII = / : are
// separators and do not belong to a span.
func spansFor(text string) []Span {
	var out []Span
	start := -1
	flush := func(end int) {
		if start >= 0 {
			out = append(out, Span{
				Text:  text[start:end],
				Start: start,
				Box: Box{
					X:      float64(start) / float64(len(text)),
					Y:      0.25,
					Width:  float64(end-start) / float64(len(text)),
					Height: 0.5,
				},
			})
			start = -1
		}
	}
	for index := 0; index < len(text); {
		r, size := utf8.DecodeRuneInString(text[index:])
		separator := unicode.IsSpace(r) || r == '=' || r == ':'
		if separator {
			flush(index)
			index += size
			continue
		}
		if start < 0 {
			start = index
		}
		index += size
	}
	flush(len(text))
	return out
}

func sameBox(a, b Box) bool {
	const epsilon = 1e-9
	return math.Abs(a.X-b.X) < epsilon && math.Abs(a.Y-b.Y) < epsilon &&
		math.Abs(a.Width-b.Width) < epsilon && math.Abs(a.Height-b.Height) < epsilon
}
