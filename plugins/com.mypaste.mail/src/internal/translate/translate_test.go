package translate

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/hook"
)

// fakeCaller answers per host, so a test can fail one service while the other
// one still speaks.
type fakeCaller struct {
	requests []hook.NetworkRequest
	status   map[string]int
	bodies   map[string]string
}

func (f *fakeCaller) Network(_ context.Context, request hook.NetworkRequest) (hook.NetworkResponse, error) {
	f.requests = append(f.requests, request)
	host := ""
	if parsed, err := url.Parse(request.URL); err == nil {
		host = parsed.Host
	}
	status := 200
	if value, ok := f.status[host]; ok {
		status = value
	}
	return hook.NetworkResponse{Status: status, Body: f.bodies[host]}, nil
}

func dj(trans, src string) string {
	encoded, err := json.Marshal(map[string]any{
		"sentences": []map[string]string{{"trans": trans}}, "src": src,
	})
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func memory(trans, detected string) string {
	encoded, err := json.Marshal(map[string]any{
		"responseData": map[string]string{
			"translatedText": trans, "detectedLanguage": detected,
		},
		"responseStatus": 200,
	})
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

// sentText reads the translated text from either service's request: Google
// carries it in the form body, MyMemory in the query string.
func sentText(request hook.NetworkRequest) string {
	parsed, err := url.Parse(request.URL)
	if err != nil {
		return ""
	}
	if value := parsed.Query().Get("q"); value != "" {
		return value
	}
	values, err := url.ParseQuery(request.Body)
	if err != nil {
		return ""
	}
	return values.Get("q")
}

func TestBlockTranslatesOneLine(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"translate.googleapis.com": dj("你好，世界", "en"),
	}}
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget, "google", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Translation != "你好，世界" || result.Source != "en" ||
		result.Target != "zh-CN" || result.Service != "google" {
		t.Fatalf("result = %+v", result)
	}
	if len(caller.requests) != 1 || sentText(caller.requests[0]) != "Hello world" {
		t.Fatalf("requests = %+v", caller.requests)
	}
	if caller.requests[0].Method != "POST" {
		t.Fatalf("method = %q", caller.requests[0].Method)
	}
}

func TestBlockFlipsTheDirectionForChinese(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"translate.googleapis.com": dj("Hello world", "zh-CN"),
	}}
	result, err := Block(context.Background(), caller, "你好，世界", AutoTarget, "google", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Target != "en" {
		t.Fatalf("target = %q", result.Target)
	}
	// The first pass detects Chinese, the second renders into English.
	if len(caller.requests) != 2 {
		t.Fatalf("requests = %d", len(caller.requests))
	}
	if !strings.Contains(caller.requests[1].URL, "tl=en") {
		t.Fatalf("second url = %q", caller.requests[1].URL)
	}
}

func TestBlockPrefersTheChosenService(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"api.mymemory.translated.net": memory("你好，世界", "en"),
	}}
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget, "mymemory", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Translation != "你好，世界" || result.Service != "mymemory" ||
		result.Source != "en" || result.Target != "zh-CN" {
		t.Fatalf("result = %+v", result)
	}
	if len(caller.requests) != 1 || caller.requests[0].Method != "GET" {
		t.Fatalf("requests = %+v", caller.requests)
	}
	if !strings.Contains(caller.requests[0].URL, "api.mymemory.translated.net") ||
		!strings.Contains(caller.requests[0].URL, "langpair=Autodetect%7Czh-CN") {
		t.Fatalf("url = %q", caller.requests[0].URL)
	}
}

func TestBlockFallsBackToTheOtherService(t *testing.T) {
	caller := &fakeCaller{
		status: map[string]int{"translate.googleapis.com": 429},
		bodies: map[string]string{"api.mymemory.translated.net": memory("你好，世界", "en")},
	}
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget, "google", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Service != "mymemory" || result.Translation != "你好，世界" {
		t.Fatalf("result = %+v", result)
	}
	if len(caller.requests) != 2 {
		t.Fatalf("requests = %d", len(caller.requests))
	}
	if !strings.Contains(caller.requests[0].URL, "translate.googleapis.com") ||
		!strings.Contains(caller.requests[1].URL, "api.mymemory.translated.net") {
		t.Fatalf("order = %+v", caller.requests)
	}
}

func TestBlockNamesBothServicesWhenBothFail(t *testing.T) {
	for status, want := range map[int]string{
		429: "请求过于频繁", 503: "暂时不可用", 403: "HTTP 403",
	} {
		caller := &fakeCaller{status: map[string]int{
			"translate.googleapis.com":    status,
			"api.mymemory.translated.net": status,
		}}
		_, err := Block(context.Background(), caller, "Hello", "zh-CN", "google", nil)
		if err == nil || !strings.Contains(err.Error(), want) ||
			!strings.Contains(err.Error(), "Google") ||
			!strings.Contains(err.Error(), "MyMemory") {
			t.Fatalf("status %d: err = %v", status, err)
		}
	}
	caller := &fakeCaller{bodies: map[string]string{
		"translate.googleapis.com":    "not json",
		"api.mymemory.translated.net": "not json",
	}}
	if _, err := Block(context.Background(), caller, "Hello", "zh-CN", "google", nil); err == nil ||
		!strings.Contains(err.Error(), "无法解析翻译结果") {
		t.Fatalf("broken answers: err = %v", err)
	}
}

func TestBlockKeepsTheWholeBlockInsideTheHostBudget(t *testing.T) {
	// 2400 runes of Chinese: the preferred Google service fails on its first
	// call of each pass, and six MyMemory chunks carry the direction probe and
	// six more the flipped pass — all inside the host's per-invocation budget.
	text := strings.Repeat("这是一段很长的中文。", MaxBlockRunes/10)
	caller := &fakeCaller{
		status: map[string]int{"translate.googleapis.com": 429},
		bodies: map[string]string{
			"api.mymemory.translated.net": memory("A long paragraph.", "zh-CN"),
		},
	}
	result, err := Block(context.Background(), caller, text, AutoTarget, "google", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Target != "en" || result.Service != "mymemory" {
		t.Fatalf("result = %+v", result)
	}
	if len(caller.requests) > maxHostCalls {
		t.Fatalf("requests = %d, over the host budget", len(caller.requests))
	}
	// The preferred service was tried first; the fallback carried the chunks.
	if !strings.Contains(caller.requests[0].URL, "translate.googleapis.com") {
		t.Fatalf("first url = %q", caller.requests[0].URL)
	}
	if !strings.Contains(caller.requests[1].URL, "api.mymemory.translated.net") {
		t.Fatalf("second url = %q", caller.requests[1].URL)
	}
}

func TestBlockRefusesWhatItCannotDo(t *testing.T) {
	caller := &fakeCaller{}
	for _, target := range []string{"", "EN", "zh_CN", "zh-CN;drop", "../../x"} {
		if _, err := Block(context.Background(), caller, "Hello", target, "google", nil); err == nil {
			t.Fatalf("target %q was accepted", target)
		}
	}
	if _, err := Block(context.Background(), caller, "Hello", "zh-CN", "deepl", nil); err == nil {
		t.Fatal("an unknown service was accepted")
	}
	if _, err := Block(context.Background(), caller, "  ", AutoTarget, "google", nil); err == nil {
		t.Fatal("empty text was accepted")
	}
	if _, err := Block(context.Background(), caller,
		strings.Repeat("a", MaxBlockRunes+1), AutoTarget, "google", nil); err == nil {
		t.Fatal("an over-long block was accepted")
	}
	if len(caller.requests) != 0 {
		t.Fatalf("refused calls still reached the network: %d", len(caller.requests))
	}
}

func TestBlockChunksALongBlock(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"translate.googleapis.com": dj("译文。", "en"),
	}}
	text := strings.Repeat("One sentence here. ", 90) // ~1710 runes
	result, err := Block(context.Background(), caller, text, "zh-CN", "google", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if len(caller.requests) != 2 {
		t.Fatalf("requests = %d", len(caller.requests))
	}
	for _, request := range caller.requests {
		if runes := len([]rune(sentText(request))); runes > googleChunkRunes {
			t.Fatalf("chunk of %d runes", runes)
		}
	}
	// CJK targets are joined without a space between chunks.
	if result.Translation != "译文。译文。" {
		t.Fatalf("translation = %q", result.Translation)
	}
}

func TestMyMemoryChunksStayUnderItsLimit(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"api.mymemory.translated.net": memory("译。", "en"),
	}}
	text := strings.Repeat("One sentence here. ", 52) // ~1000 runes
	result, err := Block(context.Background(), caller, text, "zh-CN", "mymemory", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if len(caller.requests) != 3 {
		t.Fatalf("requests = %d", len(caller.requests))
	}
	for _, request := range caller.requests {
		if runes := len([]rune(sentText(request))); runes > myMemoryChunkRunes {
			t.Fatalf("chunk of %d runes", runes)
		}
	}
	if result.Service != "mymemory" {
		t.Fatalf("service = %q", result.Service)
	}
}

// sse renders an Index-Translate answer: one delta per frame, then [DONE].
func sse(parts ...string) string {
	var body strings.Builder
	for _, part := range parts {
		encoded, err := json.Marshal(map[string]any{
			"choices": []map[string]any{{
				"delta":         map[string]string{"content": part},
				"finish_reason": nil,
			}},
		})
		if err != nil {
			panic(err)
		}
		body.WriteString("data: " + string(encoded) + "\n\n")
	}
	body.WriteString("data: [DONE]\n\n")
	return body.String()
}

func sseTruncated(part string) string {
	encoded, err := json.Marshal(map[string]any{
		"choices": []map[string]any{{
			"delta":         map[string]string{"content": part},
			"finish_reason": "length",
		}},
	})
	if err != nil {
		panic(err)
	}
	return "data: " + string(encoded) + "\n\n"
}

func jsonBody(t *testing.T, request hook.NetworkRequest) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(request.Body), &body); err != nil {
		t.Fatalf("body %q: %v", request.Body, err)
	}
	return body
}

func chat(translation string) string {
	encoded, err := json.Marshal(map[string]any{
		"choices": []map[string]any{{
			"message":       map[string]string{"content": translation},
			"finish_reason": "stop",
		}},
	})
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func messages(translation string) string {
	encoded, err := json.Marshal(map[string]any{
		"content":     []map[string]string{{"type": "text", "text": translation}},
		"stop_reason": "end_turn",
	})
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

func TestBilibiliTranslatesEnglishIntoChinese(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"index-translate.bilibili.com": sse("你好", "，世界"),
	}}
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget, "bilibili", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Translation != "你好，世界" || result.Service != "bilibili" ||
		result.Source != "en" || result.Target != "zh-CN" {
		t.Fatalf("result = %+v", result)
	}
	if len(caller.requests) != 1 {
		t.Fatalf("requests = %d", len(caller.requests))
	}
	request := caller.requests[0]
	if request.URL != bilibiliEndpoint {
		t.Fatalf("url = %q", request.URL)
	}
	body := jsonBody(t, request)
	if body["source_lang"] != "en" || body["target_lang"] != "zh" ||
		body["model"] != bilibiliModel {
		t.Fatalf("body = %+v", body)
	}
	if body["text"] != "Hello world" {
		t.Fatalf("text = %v", body["text"])
	}
	if tokens, _ := body["max_tokens"].(float64); int(tokens) != bilibiliMinTokens {
		t.Fatalf("max_tokens = %v", body["max_tokens"])
	}
}

func TestBilibiliTranslatesJapaneseIntoChinese(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"index-translate.bilibili.com": sse("你好，世界"),
	}}
	result, err := Block(context.Background(), caller, "こんにちは世界", AutoTarget, "bilibili", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Source != "ja" || result.Target != "zh-CN" {
		t.Fatalf("result = %+v", result)
	}
	body := jsonBody(t, caller.requests[0])
	if body["source_lang"] != "ja" || body["target_lang"] != "zh" {
		t.Fatalf("body = %+v", body)
	}
}

// A target Index-Translate cannot take leaves it out of the chain rather than
// asking it and drawing its refusal.
func TestBilibiliIsSkippedForOtherTargets(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"translate.googleapis.com": dj("Hallo Welt", "en"),
	}}
	result, err := Block(context.Background(), caller, "Hello world", "de", "bilibili", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Service != "google" {
		t.Fatalf("result = %+v", result)
	}
	if len(caller.requests) != 1 ||
		!strings.Contains(caller.requests[0].URL, "translate.googleapis.com") {
		t.Fatalf("requests = %+v", caller.requests)
	}
}

func TestBilibiliRefusesAPairItDoesNotHave(t *testing.T) {
	for _, probe := range []struct{ source, target string }{
		{"Hello", "ja"},
		{"你好", "zh-CN"},
		{"Hello", "ko"},
	} {
		if _, _, err := bilibiliPair(detectSource(probe.source), probe.target); err == nil {
			t.Fatalf("%s → %s was accepted", probe.source, probe.target)
		}
	}
}

func TestBilibiliTruncationFallsBack(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"index-translate.bilibili.com": sseTruncated("你好"),
		"translate.googleapis.com":     dj("你好，世界", "en"),
	}}
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget, "bilibili", nil)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Service != "google" {
		t.Fatalf("result = %+v", result)
	}
}

func TestBilibiliTokensStayInRange(t *testing.T) {
	for text, want := range map[string]int{
		"hi":                      bilibiliMinTokens,
		strings.Repeat("字", 500):  628,
		strings.Repeat("字", 2000): bilibiliMaxTokens,
	} {
		if got := bilibiliTokens(text); got != want {
			t.Fatalf("%d runes: tokens = %d, want %d", len([]rune(text)), got, want)
		}
	}
}

func TestOpenAICompatUsesTheReadersEndpoint(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"api.example.com": chat("你好，世界"),
	}}
	settings := map[string]any{"openaiurl": "https://api.example.com", "openaimodel": "my-model"}
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget, "openai", settings)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Translation != "你好，世界" || result.Service != "openai" {
		t.Fatalf("result = %+v", result)
	}
	request := caller.requests[0]
	if request.URL != "https://api.example.com/v1/chat/completions" {
		t.Fatalf("url = %q", request.URL)
	}
	body := jsonBody(t, request)
	if body["model"] != "my-model" || body["stream"] != false {
		t.Fatalf("body = %+v", body)
	}
	if _, present := request.Headers["authorization"]; present {
		t.Fatalf("the runtime set a credential header: %+v", request.Headers)
	}
}

func TestClaudeCompatUsesTheMessagesProtocol(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"192.168.1.10:8080": messages("你好，世界"),
	}}
	settings := map[string]any{"claudeurl": "http://192.168.1.10:8080"}
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget, "claude", settings)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Translation != "你好，世界" || result.Service != "claude" {
		t.Fatalf("result = %+v", result)
	}
	request := caller.requests[0]
	if request.URL != "http://192.168.1.10:8080/v1/messages" {
		t.Fatalf("url = %q", request.URL)
	}
	if request.Headers["anthropic-version"] != claudeVersion {
		t.Fatalf("headers = %+v", request.Headers)
	}
	body := jsonBody(t, request)
	if body["model"] != claudeCompat.DefaultModel {
		t.Fatalf("model = %v", body["model"])
	}
	if _, ok := body["system"].(string); !ok {
		t.Fatalf("system = %v", body["system"])
	}
}

// The key lives in the host: it never appears in the runtime's settings, its
// request body or its headers.
func TestCompatServicesNeverCarryTheKey(t *testing.T) {
	const key = "sk-should-not-travel"
	caller := &fakeCaller{bodies: map[string]string{"api.example.com": chat("你好")}}
	settings := map[string]any{
		"openaiurl": "https://api.example.com",
		"openaikey": key,
	}
	if _, err := Block(context.Background(), caller, "Hello", AutoTarget, "openai", settings); err != nil {
		t.Fatalf("Block: %v", err)
	}
	request := caller.requests[0]
	if strings.Contains(request.Body, key) {
		t.Fatalf("the key reached the body: %s", request.Body)
	}
	for name, value := range request.Headers {
		if strings.Contains(value, key) {
			t.Fatalf("the key reached header %s", name)
		}
	}
}

func TestCompatServiceWithoutAnAddressSaysWhereToFixIt(t *testing.T) {
	caller := &fakeCaller{}
	_, err := Block(context.Background(), caller, "Hello", AutoTarget, "openai", nil)
	if err == nil || !strings.Contains(err.Error(), "设置 › 扩展 › 来信") {
		t.Fatalf("err = %v", err)
	}
}

// A gateway that serves the family under its own prefix is reached at the path
// the reader typed; the default stays the family's own path.
func TestCompatServicesTakeTheReadersPath(t *testing.T) {
	caller := &fakeCaller{bodies: map[string]string{
		"api.example.com": chat("你好"),
		"gw.example.com":  messages("你好"),
	}}
	openAISettings := map[string]any{
		"openaiurl":  "https://api.example.com",
		"openaipath": "/openai/v1/chat/completions",
	}
	if _, err := Block(context.Background(), caller, "Hello", AutoTarget, "openai", openAISettings); err != nil {
		t.Fatalf("Block: %v", err)
	}
	if got := caller.requests[0].URL; got != "https://api.example.com/openai/v1/chat/completions" {
		t.Fatalf("openai url = %q", got)
	}
	claudeSettings := map[string]any{
		"claudeurl":  "https://gw.example.com",
		"claudepath": "/anthropic/v1/messages",
	}
	if _, err := Block(context.Background(), caller, "Hello", AutoTarget, "claude", claudeSettings); err != nil {
		t.Fatalf("Block: %v", err)
	}
	if got := caller.requests[1].URL; got != "https://gw.example.com/anthropic/v1/messages" {
		t.Fatalf("claude url = %q", got)
	}
	// An empty path is the protocol's own.
	for _, service := range []compatService{openAICompat, claudeCompat} {
		path, err := service.path(map[string]any{service.PathKey: "  "})
		if err != nil || path != service.DefaultPath {
			t.Fatalf("%s: path = %q, %v", service.Label, path, err)
		}
	}
}

// The path setting holds a path and nothing else: a query, a fragment or a
// whole address would put part of the request outside what the host compares.
func TestCompatPathRefusesAnythingButAPath(t *testing.T) {
	for _, raw := range []string{
		"https://api.example.com/v1/chat/completions",
		"/v1/chat/completions?key=1",
		"/v1/chat/completions#frag",
		"/v1/ chat",
		"/v1/chat\tcompletions",
		"v1/chat/completions",
		"/" + strings.Repeat("a", maxCompatPath),
	} {
		settings := map[string]any{"openaiurl": "https://api.example.com", "openaipath": raw}
		if _, _, err := openAICompat.endpoint(settings); err == nil {
			t.Fatalf("%q was accepted", raw)
		}
	}
}

func TestChainOrder(t *testing.T) {
	names := func(order []service) []string {
		out := make([]string, 0, len(order))
		for _, provider := range order {
			out = append(out, provider.name)
		}
		return out
	}
	if got := strings.Join(names(chain("bilibili", "zh-CN")), ","); got != "bilibili,google,mymemory" {
		t.Fatalf("chain = %s", got)
	}
	// The chosen fallback is not listed twice.
	if got := strings.Join(names(chain("google", "en")), ","); got != "google,mymemory" {
		t.Fatalf("chain = %s", got)
	}
	// Index-Translate cannot reach a Korean target, so it is left out.
	if got := strings.Join(names(chain("bilibili", "ko")), ","); got != "google,mymemory" {
		t.Fatalf("chain = %s", got)
	}
}
