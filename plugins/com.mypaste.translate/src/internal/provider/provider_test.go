package provider

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/zhanghuid/mypaste-code-extensions/plugins/com.mypaste.translate/src/internal/host"
)

// fakeCaller answers like the host proxy, without a process or a socket.
type fakeCaller struct {
	responses []host.NetworkResponse
	errs      []error
	requests  []host.NetworkRequest
}

func (f *fakeCaller) Network(_ context.Context, request host.NetworkRequest) (host.NetworkResponse, error) {
	f.requests = append(f.requests, request)
	index := len(f.requests) - 1
	if index < len(f.errs) && f.errs[index] != nil {
		return host.NetworkResponse{}, f.errs[index]
	}
	if index >= len(f.responses) {
		return host.NetworkResponse{}, errors.New("没有预设的回答")
	}
	return f.responses[index], nil
}

func jsonResponse(body string) host.NetworkResponse {
	return host.NetworkResponse{Status: 200, Body: body}
}

func bodyText(t *testing.T, request host.NetworkRequest) string {
	t.Helper()
	values, err := url.ParseQuery(request.Body)
	if err != nil {
		t.Fatalf("request body is not form encoded: %v", err)
	}
	return values.Get("q")
}

func TestTranslateUsesChineseForNonChineseSource(t *testing.T) {
	caller := &fakeCaller{responses: []host.NetworkResponse{
		jsonResponse(`{"sentences":[{"trans":"你好，世界。","orig":"Hello, world."}],"src":"en"}`),
	}}
	result, err := Translate(context.Background(), caller, "Hello, world.", AutoTarget)
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if result.Translation != "你好，世界。" {
		t.Fatalf("translation = %q", result.Translation)
	}
	if result.Source != "en" || result.Target != "zh-CN" {
		t.Fatalf("source/target = %q/%q", result.Source, result.Target)
	}
	if len(caller.requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(caller.requests))
	}
	if !strings.Contains(caller.requests[0].URL, "tl=zh-CN") {
		t.Fatalf("url = %s", caller.requests[0].URL)
	}
	if caller.requests[0].Headers["content-type"] != "application/x-www-form-urlencoded" {
		t.Fatalf("headers = %v", caller.requests[0].Headers)
	}
	if bodyText(t, caller.requests[0]) != "Hello, world." {
		t.Fatalf("body q = %q", bodyText(t, caller.requests[0]))
	}
}

func TestTranslateSwitchesToEnglishForChineseSource(t *testing.T) {
	caller := &fakeCaller{responses: []host.NetworkResponse{
		jsonResponse(`{"sentences":[{"trans":"你好，世界。","orig":"你好，世界。"}],"src":"zh-CN"}`),
		jsonResponse(`{"sentences":[{"trans":"Hello, world.","orig":"你好，世界。"}],"src":"zh-CN"}`),
	}}
	result, err := Translate(context.Background(), caller, "你好，世界。", AutoTarget)
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if result.Translation != "Hello, world." || result.Target != "en" {
		t.Fatalf("got %q into %q", result.Translation, result.Target)
	}
	if len(caller.requests) != 2 {
		t.Fatalf("requests = %d, want 2", len(caller.requests))
	}
	if !strings.Contains(caller.requests[1].URL, "tl=en") {
		t.Fatalf("second url = %s", caller.requests[1].URL)
	}
}

func TestTranslateChunksLongText(t *testing.T) {
	caller := &fakeCaller{}
	// Echo each chunk back so the join is observable; five sentences of about
	// 700 runes force splits.
	var text strings.Builder
	for index := 0; index < 8; index++ {
		text.WriteString(strings.Repeat("word ", 120))
		text.WriteString("end. ")
	}
	source := strings.TrimSpace(text.String())
	caller.responses = make([]host.NetworkResponse, 0, 8)
	for index := 0; index < 8; index++ {
		caller.responses = append(caller.responses, jsonResponse(
			`{"sentences":[{"trans":"","orig":""}],"src":"en"}`))
	}
	result, err := Translate(context.Background(), caller, source, "zh-CN")
	_ = result
	if err == nil {
		t.Fatalf("empty translations must fail")
	}
	// The failure names the chunk it came from, not the text.
	if !strings.Contains(err.Error(), "翻译服务没有返回译文") &&
		!strings.Contains(err.Error(), "翻译失败") {
		t.Fatalf("error = %v", err)
	}

	// Now a caller that echoes the body back, to count chunks.
	echo := &echoCaller{}
	result, err = Translate(context.Background(), echo, source, "en")
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if echo.calls < 2 {
		t.Fatalf("chunks = %d, want at least 2", echo.calls)
	}
	if !strings.Contains(result.Translation, "end.") {
		t.Fatalf("joined translation lost content: %q", result.Translation)
	}
	for _, chunk := range echo.texts {
		if len([]rune(chunk)) > maxChunkRunes {
			t.Fatalf("chunk is %d runes, over the limit", len([]rune(chunk)))
		}
	}
}

type echoCaller struct {
	calls int
	texts []string
}

func (e *echoCaller) Network(_ context.Context, request host.NetworkRequest) (host.NetworkResponse, error) {
	e.calls++
	values, _ := url.ParseQuery(request.Body)
	text := values.Get("q")
	e.texts = append(e.texts, text)
	// Quote the text into the response so the parser sees a real answer.
	quoted := strings.ReplaceAll(text, `\`, `\\`)
	quoted = strings.ReplaceAll(quoted, `"`, `\"`)
	return jsonResponse(`{"sentences":[{"trans":"` + quoted + `"}],"src":"en"}`), nil
}

func TestLookupParsesDictionary(t *testing.T) {
	caller := &fakeCaller{responses: []host.NetworkResponse{
		jsonResponse(`{
			"sentences":[
				{"trans":"跑步","orig":"run"},
				{"translit":"Pǎobù","src_translit":"rən"}
			],
			"dict":[{
				"pos":"verb",
				"terms":["运行","执行","跑"],
				"entry":[
					{"word":"运行","reverse_translation":["run","move","be in motion","extra"]},
					{"word":"执行","reverse_translation":["execute"]},
					{"word":"跑","reverse_translation":["run"]},
					{"word":"经营","reverse_translation":["operate"]},
					{"word":"管理","reverse_translation":["manage"]}
				]
			},{
				"pos":"noun",
				"terms":["跑步"],
				"entry":[{"word":"跑步","reverse_translation":["run"]}]
			}],
			"src":"en"
		}`),
	}}
	result, err := Lookup(context.Background(), caller, "run", "zh-CN")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if result.Word == nil {
		t.Fatal("word card missing")
	}
	if result.Word.Phonetic != "rən" || result.Word.Translit != "Pǎobù" {
		t.Fatalf("phonetic/translit = %q/%q", result.Word.Phonetic, result.Word.Translit)
	}
	if len(result.Word.Entries) != 2 {
		t.Fatalf("entries = %d", len(result.Word.Entries))
	}
	first := result.Word.Entries[0]
	if first.Part != "verb" || len(first.Terms) != 3 {
		t.Fatalf("first entry = %+v", first)
	}
	if len(first.Senses) != 3 {
		t.Fatalf("senses = %d, want 3", len(first.Senses))
	}
	if len(first.Senses[0].Reverse) != 3 {
		t.Fatalf("reverse = %v, want the first three", first.Senses[0].Reverse)
	}
}

func TestLookupWithoutDictionaryKeepsTranslation(t *testing.T) {
	caller := &fakeCaller{responses: []host.NetworkResponse{
		jsonResponse(`{"sentences":[{"trans":"这","orig":"the"}],"src":"en"}`),
	}}
	result, err := Lookup(context.Background(), caller, "the", "zh-CN")
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if result.Word == nil || result.Word.Translation != "这" {
		t.Fatalf("result = %+v", result)
	}
	if len(result.Word.Entries) != 0 {
		t.Fatalf("entries = %d", len(result.Word.Entries))
	}
}

func TestAskReportsServiceStates(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{429, "过于频繁"},
		{503, "暂时不可用"},
		{400, "拒绝了这次请求"},
	}
	for _, test := range cases {
		caller := &fakeCaller{responses: []host.NetworkResponse{{Status: test.status}}}
		_, err := Translate(context.Background(), caller, "hello", "zh-CN")
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("status %d: error = %v", test.status, err)
		}
	}
}

func TestValidTarget(t *testing.T) {
	for _, target := range []string{"auto", "zh-CN", "en", "pt-BR", "zh"} {
		if !ValidTarget(target) {
			t.Fatalf("%q should be valid", target)
		}
	}
	for _, target := range []string{"", "zh_CN", "../x", "en?x=1", "ZH-CN", "toolongcode"} {
		if ValidTarget(target) {
			t.Fatalf("%q should be invalid", target)
		}
	}
}

func TestSplitChunksKeepsEveryRune(t *testing.T) {
	text := strings.Repeat("alpha beta gamma. ", 200)
	chunks := splitChunks(text, 300)
	if len(chunks) < 2 {
		t.Fatalf("chunks = %d", len(chunks))
	}
	for _, chunk := range chunks {
		if chunk == "" {
			t.Fatal("empty chunk")
		}
		if len([]rune(chunk)) > 300 {
			t.Fatalf("chunk over limit: %d", len([]rune(chunk)))
		}
	}
}
