// Package translate speaks the public Google Translate web endpoint, the same
// one com.mypaste.translate uses, and turns its answer into the one line the
// mail reader draws under each block of a letter.
//
// The endpoint takes the text in a form-encoded body and needs no account or
// key; the host proxy performs the request, so this runtime never sees a
// socket or a certificate. Only translate.googleapis.com is declared in the
// manifest, and the block's text is the only thing sent.
package translate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/hook"
)

const (
	endpoint = "https://translate.googleapis.com/translate_a/single"

	// maxChunkRunes keeps one request well below the endpoint's own length
	// ceiling. A block is split on sentence or word boundaries first.
	maxChunkRunes = 1200

	// MaxBlockRunes bounds what the page may ask to translate in one call:
	// one host invocation carries at most 16 host calls, and a block longer
	// than this would need more chunks than that.
	MaxBlockRunes = 6000

	// AutoTarget asks the runtime to choose the direction: into Chinese for
	// a source that is not Chinese, into English for a source that is.
	AutoTarget = "auto"

	autoTargetChinese = "zh-CN"
	autoTargetOther   = "en"
)

// targetPattern is the syntax of a language code the page may ask for. The
// page owns the offered list; the runtime only accepts the shape, so a bug in
// the page cannot smuggle anything else into the request URL.
var targetPattern = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Za-z]{2,8})?$`)

// Caller is the host proxy this package needs. It is an interface so the
// provider can be tested without a process or a network.
type Caller interface {
	Network(ctx context.Context, request hook.NetworkRequest) (hook.NetworkResponse, error)
}

// Result is one translated block.
type Result struct {
	Translation string `json:"translation"`
	Source      string `json:"source,omitempty"`
	Target      string `json:"target"`
}

// ValidTarget reports whether the page may ask for this target.
func ValidTarget(target string) bool {
	return target == AutoTarget || targetPattern.MatchString(target)
}

// Block returns the translation of one block's text into target. With
// AutoTarget the direction is chosen from the detected source, so Chinese
// text is rendered into English and everything else into Chinese.
func Block(ctx context.Context, caller Caller, text, target string) (Result, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Result{}, errors.New("没有可翻译的原文")
	}
	if utf8.RuneCountInString(text) > MaxBlockRunes {
		return Result{}, errors.New("这一段太长，无法整段翻译")
	}
	if !ValidTarget(target) {
		return Result{}, errors.New("目标语言无效")
	}
	resolved := target
	if resolved == AutoTarget {
		resolved = autoTargetChinese
	}
	answer, err := translateChunks(ctx, caller, text, resolved)
	if err != nil {
		return Result{}, err
	}
	if target == AutoTarget && strings.HasPrefix(strings.ToLower(answer.source), "zh") {
		resolved = autoTargetOther
		if answer, err = translateChunks(ctx, caller, text, resolved); err != nil {
			return Result{}, err
		}
	}
	translation := strings.TrimSpace(answer.translation)
	if translation == "" {
		return Result{}, errors.New("翻译服务没有返回译文")
	}
	return Result{Translation: translation, Source: answer.source, Target: resolved}, nil
}

type chunked struct {
	translation string
	source      string
}

func translateChunks(ctx context.Context, caller Caller, text, target string) (chunked, error) {
	chunks := splitChunks(text, maxChunkRunes)
	parts := make([]string, 0, len(chunks))
	source := ""
	for index, chunk := range chunks {
		answer, err := ask(ctx, caller, chunk, target)
		if err != nil {
			if len(chunks) > 1 {
				return chunked{}, fmt.Errorf("第 %d 段翻译失败：%w", index+1, err)
			}
			return chunked{}, err
		}
		if source == "" {
			source = answer.source
		}
		part := strings.TrimSpace(answer.translation)
		if part != "" {
			parts = append(parts, part)
		}
	}
	return chunked{translation: joinParts(target, parts), source: source}, nil
}

// joinParts keeps Latin targets readable and CJK targets tight: the endpoint
// already returns the punctuation each chunk needs.
func joinParts(target string, parts []string) string {
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "zh") || strings.HasPrefix(lower, "ja") ||
		strings.HasPrefix(lower, "ko") {
		return strings.Join(parts, "")
	}
	return strings.Join(parts, " ")
}

// ask performs one request and reads the endpoint's dj=1 JSON answer.
func ask(ctx context.Context, caller Caller, text, target string) (answer, error) {
	query := url.Values{
		"client": {"gtx"},
		"sl":     {"auto"},
		"tl":     {target},
		"dt":     {"t"},
		"dj":     {"1"},
	}
	response, err := caller.Network(ctx, hook.NetworkRequest{
		URL:    endpoint + "?" + query.Encode(),
		Method: "POST",
		Headers: map[string]string{
			"content-type": "application/x-www-form-urlencoded",
		},
		Body: url.Values{"q": {text}}.Encode(),
	})
	if err != nil {
		return answer{}, fmt.Errorf("翻译服务不可用：%w", err)
	}
	switch {
	case response.Status == 200:
	case response.Status == 429:
		return answer{}, errors.New("翻译服务请求过于频繁，请稍后再试")
	case response.Status >= 500:
		return answer{}, errors.New("翻译服务暂时不可用，请稍后再试")
	default:
		return answer{}, fmt.Errorf("翻译服务拒绝了这次请求（HTTP %d）", response.Status)
	}
	var body struct {
		Sentences []struct {
			Trans string `json:"trans"`
		} `json:"sentences"`
		Src string `json:"src"`
	}
	if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
		return answer{}, errors.New("无法解析翻译结果")
	}
	result := answer{source: strings.TrimSpace(body.Src)}
	var joined strings.Builder
	for _, sentence := range body.Sentences {
		joined.WriteString(sentence.Trans)
	}
	result.translation = joined.String()
	return result, nil
}

type answer struct {
	translation string
	source      string
}

// splitChunks cuts text into pieces of at most limit runes, preferring
// sentence ends, then word boundaries, then a hard cut.
func splitChunks(text string, limit int) []string {
	if utf8.RuneCountInString(text) <= limit {
		return []string{text}
	}
	var chunks []string
	rest := text
	for utf8.RuneCountInString(rest) > limit {
		cut := cutAt(rest, limit)
		chunks = append(chunks, strings.TrimSpace(rest[:cut]))
		rest = strings.TrimSpace(rest[cut:])
	}
	if rest != "" {
		chunks = append(chunks, rest)
	}
	return chunks
}

// cutAt returns a byte offset at or before limit runes where the text breaks
// cleanly: after sentence punctuation, else after a space, else the limit.
func cutAt(text string, limit int) int {
	runes := []rune(text[:limitBytes(text, limit)])
	best := -1
	for index, r := range runes {
		if r == '.' || r == '!' || r == '?' || r == '。' || r == '！' || r == '？' ||
			r == '\n' {
			best = index + 1
		}
	}
	if best > limit/2 {
		return len(string(runes[:best]))
	}
	lastSpace := -1
	for index, r := range runes {
		if unicode.IsSpace(r) {
			lastSpace = index + 1
		}
	}
	if lastSpace > 0 {
		return len(string(runes[:lastSpace]))
	}
	return len(string(runes))
}

func limitBytes(text string, limit int) int {
	count := 0
	for index := range text {
		if count == limit {
			return index
		}
		count++
	}
	return len(text)
}
