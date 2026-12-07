// Package translate turns one block of recognized text into the other
// language. It calls the public Google Translate web endpoint through the
// host's network.outbound proxy; the extension never holds a socket, and the
// text leaves the machine only when the reader presses translate.
package translate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mypaste/com.mypaste.ocr/src/internal/host"
)

const (
	// Endpoint is the one declared destination in the manifest.
	Endpoint = "https://translate.googleapis.com/translate_a/single"
	// MaxTextRunes bounds one translation. Older OCR output is refused with
	// an actionable sentence instead of silently cutting the text.
	MaxTextRunes = 8000
	// chunkRunes keeps one request well below the endpoint's length ceiling.
	chunkRunes = 1200
)

// Result is one translation answer. Source and Target are the language codes
// the page names, and Chunks is how many requests it took.
type Result struct {
	Translation string
	Source      string
	Target      string
	Chunks      int
}

// Caller is the host proxy this package needs.
type Caller interface {
	Network(ctx context.Context, request host.NetworkRequest) (host.NetworkResponse, error)
}

// Direction picks the partner language for one text: Chinese text goes to
// English, everything else goes to Simplified Chinese.
func Direction(text string) (source, target string) {
	for _, r := range text {
		if unicode.Is(unicode.Han, r) {
			return "zh", "en"
		}
	}
	return "en", "zh-CN"
}

// Translate translates one block, chunking at line boundaries so a page of
// recognized lines does not turn into one oversized request.
func Translate(ctx context.Context, caller Caller, text string) (Result, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return Result{}, errors.New("没有可翻译的文字")
	}
	if utf8.RuneCountInString(trimmed) > MaxTextRunes {
		return Result{}, fmt.Errorf("文字太长，翻译最多 %d 字", MaxTextRunes)
	}
	source, target := Direction(trimmed)
	parts := chunks(trimmed)
	translated := make([]string, 0, len(parts))
	for _, part := range parts {
		answer, err := ask(ctx, caller, part, target)
		if err != nil {
			return Result{}, err
		}
		translated = append(translated, answer)
	}
	joined := normalizeJoin(translated)
	if strings.TrimSpace(joined) == "" {
		return Result{}, errors.New("翻译服务没有返回结果")
	}
	return Result{
		Translation: joined,
		Source:      source,
		Target:      target,
		Chunks:      len(parts),
	}, nil
}

func ask(ctx context.Context, caller Caller, text, target string) (string, error) {
	form := url.Values{}
	form.Set("q", text)
	endpoint := Endpoint + "?client=gtx&sl=auto&tl=" + url.QueryEscape(target) + "&dt=t&dj=1"
	answer, err := caller.Network(ctx, host.NetworkRequest{
		URL:    endpoint,
		Method: "POST",
		Headers: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded; charset=UTF-8",
		},
		Body: form.Encode(),
	})
	if err != nil {
		return "", err
	}
	if answer.Status != 200 {
		return "", fmt.Errorf("翻译服务返回了 HTTP %d", answer.Status)
	}
	var payload struct {
		Sentences []struct {
			Trans string `json:"trans"`
		} `json:"sentences"`
	}
	if err := json.Unmarshal([]byte(answer.Body), &payload); err != nil {
		return "", errors.New("无法解析翻译结果")
	}
	var builder strings.Builder
	for _, sentence := range payload.Sentences {
		builder.WriteString(sentence.Trans)
	}
	if strings.TrimSpace(builder.String()) == "" {
		return "", errors.New("翻译服务没有返回结果")
	}
	return builder.String(), nil
}

// chunks splits text into requests no longer than chunkRunes, preferring line
// boundaries and then word boundaries. The returned parts together cover the
// whole text in order.
func chunks(text string) []string {
	lines := strings.Split(text, "\n")
	parts := make([]string, 0, len(lines))
	current := ""
	flush := func() {
		if strings.TrimSpace(current) != "" {
			parts = append(parts, current)
		}
		current = ""
	}
	appendLine := func(line string) {
		if current == "" {
			current = line
			return
		}
		if utf8.RuneCountInString(current)+1+utf8.RuneCountInString(line) <= chunkRunes {
			current += "\n" + line
			return
		}
		flush()
		current = line
	}
	for _, line := range lines {
		for utf8.RuneCountInString(line) > chunkRunes {
			head, tail := splitRunes(line, chunkRunes)
			appendLine(head)
			flush()
			line = tail
		}
		appendLine(line)
	}
	flush()
	if len(parts) == 0 {
		return []string{text}
	}
	return parts
}

// splitRunes cuts at the last space within the first limit runes when there is
// one, and hard at the limit otherwise.
func splitRunes(line string, limit int) (head, tail string) {
	runes := []rune(line)
	if len(runes) <= limit {
		return line, ""
	}
	cut := limit
	for index := limit; index > limit/2; index-- {
		if unicode.IsSpace(runes[index]) {
			cut = index
			break
		}
	}
	return string(runes[:cut]), string(runes[cut:])
}

func normalizeJoin(parts []string) string {
	joined := make([]string, 0, len(parts))
	for _, part := range parts {
		joined = append(joined, strings.TrimRight(part, " \t"))
	}
	return strings.Join(joined, "\n")
}
