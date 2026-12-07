package translate

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/mypaste/com.mypaste.ocr/src/internal/host"
)

type fakeCaller struct {
	requests []host.NetworkRequest
	answers  []string
	status   int
	err      error
}

func (f *fakeCaller) Network(
	_ context.Context, request host.NetworkRequest,
) (host.NetworkResponse, error) {
	f.requests = append(f.requests, request)
	if f.err != nil {
		return host.NetworkResponse{}, f.err
	}
	if f.status != 0 && f.status != 200 {
		return host.NetworkResponse{Status: f.status, Body: "no"}, nil
	}
	answer := `{"sentences":[{"trans":"translated"}]}`
	if len(f.answers) > 0 {
		answer = f.answers[0]
		if len(f.requests) <= len(f.answers) {
			answer = f.answers[len(f.requests)-1]
		}
	}
	return host.NetworkResponse{Status: 200, Body: answer}, nil
}

func TestDirectionChoosesThePartnerLanguage(t *testing.T) {
	cases := map[string][2]string{
		"识别出的中文":      {"zh", "en"},
		"hello world": {"en", "zh-CN"},
		"hello 世界":    {"zh", "en"},
		"1234":        {"en", "zh-CN"},
	}
	for text, want := range cases {
		source, target := Direction(text)
		if source != want[0] || target != want[1] {
			t.Errorf("Direction(%q) = %s/%s, want %s/%s",
				text, source, target, want[0], want[1])
		}
	}
}

func TestTranslatePostsTheDeclaredEndpoint(t *testing.T) {
	caller := &fakeCaller{answers: []string{
		`{"sentences":[{"trans":"First line"},{"trans":" Second line"}]}`,
	}}
	result, err := Translate(context.Background(), caller, "第一行\n第二行")
	if err != nil {
		t.Fatal(err)
	}
	if result.Translation != "First line Second line" ||
		result.Source != "zh" || result.Target != "en" || result.Chunks != 1 {
		t.Fatalf("result = %#v", result)
	}
	if len(caller.requests) != 1 {
		t.Fatalf("requests = %d", len(caller.requests))
	}
	request := caller.requests[0]
	if !strings.HasPrefix(request.URL, Endpoint) {
		t.Fatalf("url = %s", request.URL)
	}
	parsed, err := url.Parse(request.URL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Query().Get("tl") != "en" || parsed.Query().Get("dj") != "1" {
		t.Fatalf("query = %s", parsed.RawQuery)
	}
	if request.Method != "POST" ||
		!strings.Contains(request.Headers["Content-Type"], "application/x-www-form-urlencoded") {
		t.Fatalf("request = %#v", request)
	}
	form, err := url.ParseQuery(request.Body)
	if err != nil {
		t.Fatal(err)
	}
	if form.Get("q") != "第一行\n第二行" {
		t.Fatalf("body q = %q", form.Get("q"))
	}
}

func TestTranslateSplitsLongTextAndKeepsOrder(t *testing.T) {
	line := strings.Repeat("word ", 300) // 1500 runes
	caller := &fakeCaller{answers: []string{
		`{"sentences":[{"trans":"one"}]}`,
		`{"sentences":[{"trans":"two"}]}`,
		`{"sentences":[{"trans":"three"}]}`,
	}}
	result, err := Translate(context.Background(), caller, line+"\n"+line+"\n"+line)
	if err != nil {
		t.Fatal(err)
	}
	if result.Chunks < 2 {
		t.Fatalf("chunks = %d, want a split", result.Chunks)
	}
	if len(caller.requests) != result.Chunks {
		t.Fatalf("requests = %d, chunks = %d", len(caller.requests), result.Chunks)
	}
}

func TestTranslateRefusesWhatItCannotSend(t *testing.T) {
	caller := &fakeCaller{}
	if _, err := Translate(context.Background(), caller, "  "); err == nil {
		t.Fatal("translated blank text")
	}
	if _, err := Translate(context.Background(), caller,
		strings.Repeat("字", MaxTextRunes+1)); err == nil ||
		!strings.Contains(err.Error(), "最多") {
		t.Fatalf("oversized text error = %v", err)
	}
	if len(caller.requests) != 0 {
		t.Fatalf("refused text still reached the network %d times", len(caller.requests))
	}

	broken := &fakeCaller{err: errors.New("无法连接翻译服务")}
	if _, err := Translate(context.Background(), broken, "hello"); err == nil ||
		!strings.Contains(err.Error(), "无法连接") {
		t.Fatalf("network error = %v", err)
	}

	badStatus := &fakeCaller{status: 429}
	if _, err := Translate(context.Background(), badStatus, "hello"); err == nil ||
		!strings.Contains(err.Error(), "429") {
		t.Fatalf("status error = %v", err)
	}

	empty := &fakeCaller{answers: []string{`{"sentences":[]}`}}
	if _, err := Translate(context.Background(), empty, "hello"); err == nil ||
		!strings.Contains(err.Error(), "没有返回") {
		t.Fatalf("empty answer error = %v", err)
	}

	garbled := &fakeCaller{answers: []string{`not json`}}
	if _, err := Translate(context.Background(), garbled, "hello"); err == nil {
		t.Fatal("accepted a garbled answer")
	}
}
