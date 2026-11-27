// Package translate speaks the translation services the reader offers, and
// turns their answers into the one line the mail reader draws under each block
// of a letter.
//
// Five services are built in. Google's public web endpoint, MyMemory's keyless
// API and Bilibili's Index-Translate need no account; Index-Translate only
// translates between Chinese, English and Japanese. Two more carry a key the
// host keeps: any OpenAI-compatible and any Anthropic-compatible service whose
// address and model the reader names in the extension's settings. The person
// picks a preferred one in the settings sheet; Google and MyMemory stand behind
// it, so a bad day at one service does not take translation away. The host
// proxy performs every request, so this runtime never sees a socket, a
// certificate or a credential; each service's host is declared in the manifest
// (or typed by the reader for a compatible one), and the block's text is the
// only thing sent.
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
	googleEndpoint   = "https://translate.googleapis.com/translate_a/single"
	myMemoryEndpoint = "https://api.mymemory.translated.net/get"

	// maxHostCalls mirrors the host's per-invocation budget: one page ask is
	// one host invocation, and every chunk is one host call. The direction
	// probe and the flipped second pass spend from the same budget, so a block
	// is sized to leave room for both.
	maxHostCalls = 16

	// googleChunkRunes keeps one Google request well below the endpoint's own
	// length ceiling. A block is split on sentence or word boundaries first.
	googleChunkRunes = 1200

	// myMemoryChunkRunes stays under MyMemory's documented 500-character
	// query limit with room to spare.
	myMemoryChunkRunes = 400

	// MaxBlockRunes bounds what the page may ask to translate in one call:
	// even the fallback service fits its chunks twice (auto direction probe
	// plus the flipped pass) inside the host's call budget.
	MaxBlockRunes = 2400

	// AutoTarget asks the runtime to choose the direction: into Chinese for
	// a source that is not Chinese, into English for a source that is.
	AutoTarget = "auto"

	// DefaultService is the preferred service before the person changes it.
	DefaultService = "google"

	autoTargetChinese = "zh-CN"
	autoTargetOther   = "en"
)

// Services are the translation services the reader offers, in the order the
// settings sheet shows them. The page mirrors this list.
var Services = []string{"google", "mymemory", "bilibili", "openai", "claude"}

// targetPattern is the syntax of a language code the page may ask for. The
// page owns the offered list; the runtime only accepts the shape, so a bug in
// the page cannot smuggle anything else into the request URL.
var targetPattern = regexp.MustCompile(`^[a-z]{2,3}(?:-[A-Za-z]{2,8})?$`)

// Caller is the host proxy this package needs. It is an interface so the
// providers can be tested without a process or a network.
type Caller interface {
	Network(ctx context.Context, request hook.NetworkRequest) (hook.NetworkResponse, error)
}

// Result is one translated block.
type Result struct {
	Translation string `json:"translation"`
	Source      string `json:"source,omitempty"`
	Target      string `json:"target"`
	// Service names the service that actually answered — the preferred one,
	// or the fallback when the preferred one failed.
	Service string `json:"service"`
}

// ValidTarget reports whether the page may ask for this target.
func ValidTarget(target string) bool {
	return target == AutoTarget || targetPattern.MatchString(target)
}

// ValidService reports whether the page may prefer this service.
func ValidService(name string) bool {
	for _, service := range Services {
		if service == name {
			return true
		}
	}
	return false
}

// NormalizeService turns an unknown or empty name into the default, so a
// preference written by an older version keeps working.
func NormalizeService(name string) string {
	if ValidService(name) {
		return name
	}
	return DefaultService
}

// service is one provider: where to send, how much text one request may carry,
// and how to read the answer. ask receives the invocation's non-secret settings
// because a compatible service finds its address and model there; the keyless
// ones ignore them.
type service struct {
	name     string
	label    string
	maxRunes int
	// supports reports whether the service can translate into this target. A
	// nil supports means every target the page offers.
	supports func(target string) bool
	ask      func(ctx context.Context, caller Caller, text, target string,
		settings map[string]any) (answer, error)
}

var google = service{
	name: "google", label: "Google",
	maxRunes: googleChunkRunes, ask: askGoogle,
}

var myMemory = service{
	name: "mymemory", label: "MyMemory",
	maxRunes: myMemoryChunkRunes, ask: askMyMemory,
}

var bilibili = service{
	name: "bilibili", label: "Index-Translate",
	maxRunes: bilibiliMaxChunkRunes, supports: bilibiliTarget, ask: askBilibili,
}

var openAI = service{
	name: "openai", label: openAICompat.Label,
	maxRunes: googleChunkRunes, ask: askOpenAI,
}

var claude = service{
	name: "claude", label: claudeCompat.Label,
	maxRunes: googleChunkRunes, ask: askClaude,
}

// providerFor names the service behind an ID.
func providerFor(id string) (service, bool) {
	switch NormalizeService(id) {
	case google.name:
		return google, true
	case myMemory.name:
		return myMemory, true
	case bilibili.name:
		return bilibili, true
	case openAI.name:
		return openAI, true
	case claude.name:
		return claude, true
	}
	return service{}, false
}

// chain returns the services in the order they should be tried: the preferred
// one first, then Google and MyMemory as the general fallbacks. A service that
// cannot take this target — Index-Translate outside zh/en/ja — is left out
// rather than asked and refused.
func chain(preferred, target string) []service {
	order := make([]service, 0, 3)
	add := func(candidate service) {
		if candidate.supports != nil && !candidate.supports(target) {
			return
		}
		for _, present := range order {
			if present.name == candidate.name {
				return
			}
		}
		order = append(order, candidate)
	}
	if chosen, ok := providerFor(preferred); ok {
		add(chosen)
	}
	add(google)
	add(myMemory)
	return order
}

// Block returns the translation of one block's text into target. With
// AutoTarget the direction is chosen from the detected source, so Chinese
// text is rendered into English and everything else into Chinese. The
// preferred service is tried first and Google or MyMemory behind it; an
// unknown preferred service is refused rather than silently substituted.
// settings carries the declared non-secret settings the host attached to this
// invocation; the compatible services read their address and model from it.
func Block(
	ctx context.Context, caller Caller, text, target, preferred string, settings map[string]any,
) (Result, error) {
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
	if !ValidService(preferred) {
		return Result{}, errors.New("翻译服务无效")
	}
	budget := maxHostCalls
	resolved := target
	if resolved == AutoTarget {
		resolved = autoTargetChinese
	}
	answer, used, err := translateChunks(
		ctx, caller, text, resolved, chain(preferred, resolved), settings, &budget)
	if err != nil {
		return Result{}, err
	}
	if target == AutoTarget && strings.HasPrefix(strings.ToLower(answer.source), "zh") {
		resolved = autoTargetOther
		// The service that detected the direction leads the flipped pass; the
		// fallbacks still stand behind it if this pass fails.
		order := chain(used.name, resolved)
		answer, used, err = translateChunks(
			ctx, caller, text, resolved, order, settings, &budget)
		if err != nil {
			return Result{}, err
		}
	}
	translation := strings.TrimSpace(answer.translation)
	if translation == "" {
		return Result{}, errors.New("翻译服务没有返回译文")
	}
	return Result{Translation: translation, Source: answer.source, Target: resolved, Service: used.name}, nil
}

type chunked struct {
	translation string
	source      string
}

// translateChunks runs one text through the service chain and returns the
// first complete answer. A service that fails part-way keeps whatever budget
// it spent; the next one only gets what is left.
func translateChunks(
	ctx context.Context, caller Caller, text, target string,
	order []service, settings map[string]any, budget *int,
) (chunked, service, error) {
	var failures []string
	for _, provider := range order {
		answer, err := translateWith(ctx, caller, provider, text, target, settings, budget)
		if err == nil {
			return answer, provider, nil
		}
		failures = append(failures, provider.label+"："+err.Error())
	}
	return chunked{}, service{}, fmt.Errorf("翻译服务不可用（%s）", strings.Join(failures, "；"))
}

func translateWith(
	ctx context.Context, caller Caller, provider service, text, target string,
	settings map[string]any, budget *int,
) (chunked, error) {
	chunks := splitChunks(text, provider.maxRunes)
	if len(chunks) > *budget {
		return chunked{}, fmt.Errorf("这一段需要 %d 次请求，超出本次可用的 %d 次", len(chunks), *budget)
	}
	parts := make([]string, 0, len(chunks))
	source := ""
	for index, chunk := range chunks {
		if *budget <= 0 {
			return chunked{}, errors.New("本次请求次数已用完")
		}
		answer, err := provider.ask(ctx, caller, chunk, target, settings)
		*budget = *budget - 1
		if err != nil {
			if len(chunks) > 1 {
				return chunked{}, fmt.Errorf("第 %d 段：%w", index+1, err)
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

// joinParts keeps Latin targets readable and CJK targets tight: the services
// already return the punctuation each chunk needs.
func joinParts(target string, parts []string) string {
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "zh") || strings.HasPrefix(lower, "ja") ||
		strings.HasPrefix(lower, "ko") {
		return strings.Join(parts, "")
	}
	return strings.Join(parts, " ")
}

// askGoogle performs one request against Google's web endpoint and reads its
// dj=1 JSON answer.
func askGoogle(
	ctx context.Context, caller Caller, text, target string, _ map[string]any,
) (answer, error) {
	query := url.Values{
		"client": {"gtx"},
		"sl":     {"auto"},
		"tl":     {target},
		"dt":     {"t"},
		"dj":     {"1"},
	}
	response, err := caller.Network(ctx, hook.NetworkRequest{
		URL:    googleEndpoint + "?" + query.Encode(),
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

// askMyMemory performs one request against MyMemory's keyless API. It always
// asks the source to be detected; the answer names the detected language, so
// the reader can flip the direction for Chinese text like it does with Google.
func askMyMemory(
	ctx context.Context, caller Caller, text, target string, _ map[string]any,
) (answer, error) {
	query := url.Values{
		"q":        {text},
		"langpair": {"Autodetect|" + target},
	}
	response, err := caller.Network(ctx, hook.NetworkRequest{
		URL:    myMemoryEndpoint + "?" + query.Encode(),
		Method: "GET",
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
		Data struct {
			Translated string `json:"translatedText"`
			Detected   string `json:"detectedLanguage"`
		} `json:"responseData"`
		Details string `json:"responseDetails"`
		Quota   bool   `json:"quotaFinished"`
		// Status arrives as a number on success and as a quoted string on a
		// refusal, so it is read separately below instead of as an int.
		Status json.RawMessage `json:"responseStatus"`
	}
	if err := json.Unmarshal([]byte(response.Body), &body); err != nil {
		return answer{}, errors.New("无法解析翻译结果")
	}
	if !rawIs200(body.Status) {
		if body.Details != "" {
			return answer{}, errors.New(body.Details)
		}
		return answer{}, errors.New("翻译服务拒绝了这次请求")
	}
	if body.Quota {
		return answer{}, errors.New("翻译服务的当日额度已用完")
	}
	translated := strings.TrimSpace(body.Data.Translated)
	if strings.HasPrefix(translated, "MYMEMORY WARNING") {
		return answer{}, errors.New("翻译服务的当日额度已用完")
	}
	if translated == "" {
		return answer{}, errors.New("翻译服务没有返回译文")
	}
	return answer{translation: translated, source: strings.TrimSpace(body.Data.Detected)}, nil
}

// rawIs200 reads MyMemory's responseStatus, which may be 200 or "200".
func rawIs200(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed == "200" || trimmed == `"200"`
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
