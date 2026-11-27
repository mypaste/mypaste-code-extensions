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
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget, "google")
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
	result, err := Block(context.Background(), caller, "你好，世界", AutoTarget, "google")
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
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget, "mymemory")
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
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget, "google")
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
		_, err := Block(context.Background(), caller, "Hello", "zh-CN", "google")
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
	if _, err := Block(context.Background(), caller, "Hello", "zh-CN", "google"); err == nil ||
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
	result, err := Block(context.Background(), caller, text, AutoTarget, "google")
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
		if _, err := Block(context.Background(), caller, "Hello", target, "google"); err == nil {
			t.Fatalf("target %q was accepted", target)
		}
	}
	if _, err := Block(context.Background(), caller, "Hello", "zh-CN", "deepl"); err == nil {
		t.Fatal("an unknown service was accepted")
	}
	if _, err := Block(context.Background(), caller, "  ", AutoTarget, "google"); err == nil {
		t.Fatal("empty text was accepted")
	}
	if _, err := Block(context.Background(), caller,
		strings.Repeat("a", MaxBlockRunes+1), AutoTarget, "google"); err == nil {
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
	result, err := Block(context.Background(), caller, text, "zh-CN", "google")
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
	result, err := Block(context.Background(), caller, text, "zh-CN", "mymemory")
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
