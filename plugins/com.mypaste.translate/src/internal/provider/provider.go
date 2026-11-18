// Package provider speaks the public Google Translate web endpoint and turns
// its answer into the small JSON the translation page draws.
//
// The endpoint takes the text in a form-encoded body and needs no account or
// key; the host proxy performs the request, so the runtime never sees a
// socket or a certificate. Only translate.googleapis.com is declared in the
// manifest, and the source text is the only thing sent.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.translate/src/internal/host"
)

const (
	endpoint = "https://translate.googleapis.com/translate_a/single"

	// maxChunkRunes keeps one request well below the endpoint's own length
	// ceiling. A paragraph is split on sentence or word boundaries first.
	maxChunkRunes = 1200

	// AutoTarget asks the runtime to choose the direction: into Chinese for a
	// source that is not Chinese, into English for a source that is.
	AutoTarget = "auto"

	autoTargetChinese = "zh-CN"
	autoTargetOther   = "en"

	maxWordRunes = 64
)

// targetPattern is the syntax of a language code the page may ask for. The
// page owns the offered list; the runtime only accepts the shape, so a bug in
// the page cannot smuggle anything else into the request URL.
var targetPattern = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Za-z]{2,8})?$`)

// Caller is the host proxy this runtime needs. It is an interface so the
// provider can be tested without a process or a network.
type Caller interface {
	Network(ctx context.Context, request host.NetworkRequest) (host.NetworkResponse, error)
}

// Result is one translated paragraph.
type Result struct {
	Translation string `json:"translation"`
	Source      string `json:"source,omitempty"`
	Target      string `json:"target"`
	Word        *Word  `json:"word,omitempty"`
}

// Word is the dictionary card for one word or phrase.
type Word struct {
	Term        string  `json:"term"`
	Phonetic    string  `json:"phonetic,omitempty"`
	Translit    string  `json:"translit,omitempty"`
	Translation string  `json:"translation,omitempty"`
	Entries     []Entry `json:"entries,omitempty"`
}

// Entry groups senses by part of speech, in the order the service ranks them.
type Entry struct {
	Part   string   `json:"part"`
	Terms  []string `json:"terms,omitempty"`
	Senses []Sense  `json:"senses,omitempty"`
}

// Sense is one sense with a few reverse translations for disambiguation.
type Sense struct {
	Word    string   `json:"word"`
	Reverse []string `json:"reverse,omitempty"`
}

// ValidTarget reports whether the page may ask for this target.
func ValidTarget(target string) bool {
	return target == AutoTarget || targetPattern.MatchString(target)
}

// Translate returns the translation of text into target. With AutoTarget the
// direction is chosen from the detected source, so Chinese text is rendered
// into English and everything else into Chinese.
func Translate(ctx context.Context, caller Caller, text, target string) (Result, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Result{}, errors.New("没有可翻译的原文")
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
	if strings.TrimSpace(answer.translation) == "" {
		return Result{}, errors.New("翻译服务没有返回译文")
	}
	return Result{
		Translation: answer.translation,
		Source:      answer.source,
		Target:      resolved,
	}, nil
}

// Lookup returns the dictionary card for one word or phrase. A word without
// dictionary entries still returns its plain translation.
func Lookup(ctx context.Context, caller Caller, word, target string) (Result, error) {
	word = strings.TrimSpace(word)
	if word == "" {
		return Result{}, errors.New("没有可查询的单词")
	}
	if len([]rune(word)) > maxWordRunes {
		return Result{}, errors.New("一次只能查询一个单词或短语")
	}
	if !ValidTarget(target) {
		return Result{}, errors.New("目标语言无效")
	}
	requested := target
	if requested == AutoTarget {
		requested = autoTargetChinese
	}
	answer, err := ask(ctx, caller, word, requested)
	if err != nil {
		return Result{}, err
	}
	if target == AutoTarget && strings.HasPrefix(strings.ToLower(answer.source), "zh") {
		requested = autoTargetOther
		if answer, err = ask(ctx, caller, word, requested); err != nil {
			return Result{}, err
		}
	}
	card := &Word{Term: word, Translation: strings.TrimSpace(answer.translation)}
	if len(answer.translit) > 1 {
		card.Translit = answer.translit
	}
	if len(answer.phonetic) > 1 {
		card.Phonetic = answer.phonetic
	}
	for _, group := range answer.dict {
		if len(card.Entries) >= 4 {
			break
		}
		part := strings.TrimSpace(group.Pos)
		if part == "" {
			continue
		}
		entry := Entry{Part: part}
		for _, term := range group.Terms {
			term = strings.TrimSpace(term)
			if term == "" {
				continue
			}
			entry.Terms = append(entry.Terms, term)
			if len(entry.Terms) >= 6 {
				break
			}
		}
		for _, sense := range group.Entry {
			meaning := strings.TrimSpace(sense.Word)
			if meaning == "" {
				continue
			}
			item := Sense{Word: meaning}
			for _, reverse := range sense.Reverse {
				reverse = strings.TrimSpace(reverse)
				if reverse == "" {
					continue
				}
				item.Reverse = append(item.Reverse, reverse)
				if len(item.Reverse) >= 3 {
					break
				}
			}
			entry.Senses = append(entry.Senses, item)
			if len(entry.Senses) >= 3 {
				break
			}
		}
		card.Entries = append(card.Entries, entry)
	}
	if card.Translation == "" && len(card.Entries) == 0 {
		return Result{}, errors.New("没有查到这个词的释义")
	}
	return Result{
		Translation: card.Translation,
		Source:      answer.source,
		Target:      requested,
		Word:        card,
	}, nil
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

type answer struct {
	translation string
	source      string
	phonetic    string
	translit    string
	dict        []struct {
		Pos   string   `json:"pos"`
		Terms []string `json:"terms"`
		Entry []struct {
			Word    string   `json:"word"`
			Reverse []string `json:"reverse_translation"`
		} `json:"entry"`
	}
}

// ask performs one request and reads the endpoint's dj=1 JSON answer.
func ask(ctx context.Context, caller Caller, text, target string) (answer, error) {
	query := url.Values{
		"client": {"gtx"},
		"sl":     {"auto"},
		"tl":     {target},
		"dt":     {"t", "bd", "rm"},
		"dj":     {"1"},
	}
	response, err := caller.Network(ctx, host.NetworkRequest{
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
			Trans       string `json:"trans"`
			Translit    string `json:"translit"`
			SrcTranslit string `json:"src_translit"`
		} `json:"sentences"`
		Dict []struct {
			Pos   string   `json:"pos"`
			Terms []string `json:"terms"`
			Entry []struct {
				Word    string   `json:"word"`
				Reverse []string `json:"reverse_translation"`
			} `json:"entry"`
		} `json:"dict"`
		Src string `json:"src"`
	}
	if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
		return answer{}, errors.New("无法解析翻译结果")
	}
	result := answer{source: strings.TrimSpace(body.Src)}
	var joined strings.Builder
	for _, sentence := range body.Sentences {
		if sentence.Trans != "" {
			joined.WriteString(sentence.Trans)
		}
		if result.translit == "" && len([]rune(sentence.Translit)) > 1 {
			result.translit = sentence.Translit
		}
		if result.phonetic == "" && len([]rune(sentence.SrcTranslit)) > 1 {
			result.phonetic = sentence.SrcTranslit
		}
	}
	result.translation = joined.String()
	result.dict = body.Dict
	return result, nil
}

// splitChunks cuts text into at most limit runes each, preferring sentence
// ends and then whitespace, so a long paragraph keeps its own punctuation.
func splitChunks(text string, limit int) []string {
	runes := []rune(text)
	if len(runes) <= limit {
		return []string{strings.TrimSpace(text)}
	}
	var chunks []string
	for start := 0; start < len(runes); {
		if len(runes)-start <= limit {
			chunk := strings.TrimSpace(string(runes[start:]))
			if chunk != "" {
				chunks = append(chunks, chunk)
			}
			break
		}
		end := start + limit
		cut := -1
		for index := end; index > start+limit/2; index-- {
			if isSentenceEnd(runes[index-1]) &&
				(index == len(runes) || unicode.IsSpace(runes[index])) {
				cut = index
				break
			}
		}
		if cut < 0 {
			for index := end; index > start+limit/2; index-- {
				if unicode.IsSpace(runes[index-1]) {
					cut = index
					break
				}
			}
		}
		if cut < 0 {
			cut = end
		}
		chunk := strings.TrimSpace(string(runes[start:cut]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		start = cut
	}
	return chunks
}

func isSentenceEnd(r rune) bool {
	switch r {
	case '.', '!', '?', '。', '！', '？', '…', '；', ';', '\n':
		return true
	}
	return false
}
