package translate

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.mail/src/internal/hook"
)

type fakeCaller struct {
	status  int
	body    string
	request []hook.NetworkRequest
}

func (f *fakeCaller) Network(_ context.Context, request hook.NetworkRequest) (hook.NetworkResponse, error) {
	f.request = append(f.request, request)
	status := f.status
	if status == 0 {
		status = 200
	}
	return hook.NetworkResponse{Status: status, Body: f.body}, nil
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

func sentText(request hook.NetworkRequest) string {
	parsed, err := url.Parse(request.URL)
	if err != nil {
		return ""
	}
	if parsed.Host != "translate.googleapis.com" {
		return ""
	}
	values, err := url.ParseQuery(request.Body)
	if err != nil {
		return ""
	}
	return values.Get("q")
}

func TestBlockTranslatesOneLine(t *testing.T) {
	caller := &fakeCaller{body: dj("你好，世界", "en")}
	result, err := Block(context.Background(), caller, "Hello world", AutoTarget)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Translation != "你好，世界" || result.Source != "en" || result.Target != "zh-CN" {
		t.Fatalf("result = %+v", result)
	}
	if len(caller.request) != 1 || sentText(caller.request[0]) != "Hello world" {
		t.Fatalf("requests = %+v", caller.request)
	}
	if caller.request[0].Method != "POST" {
		t.Fatalf("method = %q", caller.request[0].Method)
	}
}

func TestBlockFlipsTheDirectionForChinese(t *testing.T) {
	caller := &fakeCaller{body: dj("Hello world", "zh-CN")}
	result, err := Block(context.Background(), caller, "你好，世界", AutoTarget)
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if result.Target != "en" {
		t.Fatalf("target = %q", result.Target)
	}
	// The first pass detects Chinese, the second renders into English.
	if len(caller.request) != 2 {
		t.Fatalf("requests = %d", len(caller.request))
	}
	if !strings.Contains(caller.request[1].URL, "tl=en") {
		t.Fatalf("second url = %q", caller.request[1].URL)
	}
}

func TestBlockRefusesATargetItCannotName(t *testing.T) {
	caller := &fakeCaller{body: dj("x", "en")}
	for _, target := range []string{"", "EN", "zh_CN", "zh-CN;drop", "../../x"} {
		if _, err := Block(context.Background(), caller, "Hello", target); err == nil {
			t.Fatalf("target %q was accepted", target)
		}
	}
	if _, err := Block(context.Background(), caller, "  ", AutoTarget); err == nil {
		t.Fatal("empty text was accepted")
	}
	if _, err := Block(context.Background(), caller, strings.Repeat("a", MaxBlockRunes+1), AutoTarget); err == nil {
		t.Fatal("an over-long block was accepted")
	}
	if len(caller.request) != 0 {
		t.Fatalf("refused calls still reached the network: %d", len(caller.request))
	}
}

func TestBlockChunksALongBlock(t *testing.T) {
	caller := &fakeCaller{body: dj("译文。", "en")}
	text := strings.Repeat("One sentence here. ", 90) // ~1710 runes
	result, err := Block(context.Background(), caller, text, "zh-CN")
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	if len(caller.request) != 2 {
		t.Fatalf("requests = %d", len(caller.request))
	}
	for _, request := range caller.request {
		if runes := len([]rune(sentText(request))); runes > maxChunkRunes {
			t.Fatalf("chunk of %d runes", runes)
		}
	}
	// CJK targets are joined without a space between chunks.
	if result.Translation != "译文。译文。" {
		t.Fatalf("translation = %q", result.Translation)
	}
}

func TestBlockMapsTheServiceStatuses(t *testing.T) {
	for status, want := range map[int]string{
		429: "翻译服务请求过于频繁", 503: "翻译服务暂时不可用", 403: "HTTP 403",
	} {
		caller := &fakeCaller{status: status, body: "{}"}
		_, err := Block(context.Background(), caller, "Hello", "zh-CN")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("status %d: err = %v", status, err)
		}
	}
	caller := &fakeCaller{body: "not json"}
	if _, err := Block(context.Background(), caller, "Hello", "zh-CN"); err == nil {
		t.Fatal("a broken answer was accepted")
	}
}
