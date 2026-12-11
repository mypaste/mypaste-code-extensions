package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/mypaste/com.mypaste.image-edit/src/internal/detect"
	"github.com/mypaste/com.mypaste.image-edit/src/internal/host"
)

type fakeCaller struct {
	recognize      func(ctx context.Context, entryID int64, region *Region) (host.Recognition, error)
	recognizeBoxes func(ctx context.Context, entryID int64) ([]detect.Line, error)
	copyText       func(ctx context.Context, text string) error
}

func (f *fakeCaller) Recognize(
	ctx context.Context, entryID int64, region *Region,
) (host.Recognition, error) {
	return f.recognize(ctx, entryID, region)
}

func (f *fakeCaller) RecognizeBoxes(
	ctx context.Context, entryID int64,
) ([]detect.Line, error) {
	return f.recognizeBoxes(ctx, entryID)
}

func (f *fakeCaller) CopyText(ctx context.Context, text string) error {
	return f.copyText(ctx, text)
}

func TestHandleRecognizeWithRegion(t *testing.T) {
	var gotEntry int64
	var gotRegion *Region
	caller := &fakeCaller{
		recognize: func(_ context.Context, entryID int64, region *Region) (host.Recognition, error) {
			gotEntry, gotRegion = entryID, region
			return host.Recognition{Text: "你好", Lines: 1}, nil
		},
	}
	answer, err := Handle(context.Background(), caller, []byte(
		`{"action":"ocr","entryId":7,"region":{"x":0.25,"y":0.5,"width":0.5,"height":0.5}}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	if !answer.OK || answer.Text != "你好" || answer.Lines != 1 {
		t.Fatalf("answer = %#v", answer)
	}
	if gotEntry != 7 || gotRegion == nil || gotRegion.X != 0.25 || gotRegion.Width != 0.5 {
		t.Fatalf("caller got entry %d region %#v", gotEntry, gotRegion)
	}
}

func TestHandleRecognizeWithoutRegion(t *testing.T) {
	caller := &fakeCaller{
		recognize: func(_ context.Context, _ int64, region *Region) (host.Recognition, error) {
			if region != nil {
				t.Fatalf("region = %#v, want nil", region)
			}
			return host.Recognition{Text: "all"}, nil
		},
	}
	if _, err := Handle(context.Background(), caller, []byte(`{"action":"ocr","entryId":1}`)); err != nil {
		t.Fatal(err)
	}
}

func TestHandleRejectsBadRequests(t *testing.T) {
	caller := &fakeCaller{
		recognize: func(context.Context, int64, *Region) (host.Recognition, error) {
			t.Fatal("recognize should not be called")
			return host.Recognition{}, nil
		},
		recognizeBoxes: func(context.Context, int64) ([]detect.Line, error) {
			t.Fatal("recognizeBoxes should not be called")
			return nil, nil
		},
		copyText: func(context.Context, string) error {
			t.Fatal("copy should not be called")
			return nil
		},
	}
	cases := []struct {
		name string
		raw  string
		code string
	}{
		{"malformed", `{`, "bad-json"},
		{"unknown field", `{"action":"ocr","entryId":1,"extra":true}`, "bad-json"},
		{"missing action", `{}`, "missing-action"},
		{"unknown action", `{"action":"delete"}`, "unknown-action"},
		{"missing entry", `{"action":"ocr"}`, "no-entry"},
		{"zero entry", `{"action":"redact","entryId":0}`, "no-entry"},
		{"region out of bounds", `{"action":"ocr","entryId":1,"region":{"x":0.6,"y":0,"width":0.5,"height":1}}`, "bad-region"},
		{"region empty", `{"action":"ocr","entryId":1,"region":{"x":0.5,"y":0.5,"width":0,"height":0.2}}`, "bad-region"},
		{"empty copy", `{"action":"copy","entryId":1,"text":""}`, "empty-text"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := Handle(context.Background(), caller, []byte(test.raw))
			var refusal *Error
			if !errors.As(err, &refusal) || refusal.Code != test.code {
				t.Fatalf("err = %#v, want code %q", err, test.code)
			}
		})
	}
}

func TestHandleOldHostAsksForUpdate(t *testing.T) {
	for _, message := range []string{
		"文字识别方法无效",
		"文字识别参数无效",
		"未知的宿主服务",
		"host does not support ocr.read",
	} {
		caller := &fakeCaller{
			recognize: func(context.Context, int64, *Region) (host.Recognition, error) {
				return host.Recognition{}, errors.New(message)
			},
		}
		_, err := Handle(context.Background(), caller,
			[]byte(`{"action":"ocr","entryId":1}`))
		var refusal *Error
		if !errors.As(err, &refusal) || refusal.Code != "host-update" ||
			refusal.Message != "请更新 MyPaste 后再使用" {
			t.Fatalf("err for %q = %#v", message, err)
		}
	}
}

func TestHandleKeepsOtherHostErrors(t *testing.T) {
	caller := &fakeCaller{
		recognizeBoxes: func(context.Context, int64) ([]detect.Line, error) {
			return nil, errors.New("图片识别失败")
		},
	}
	_, err := Handle(context.Background(), caller,
		[]byte(`{"action":"redact","entryId":1}`))
	var refusal *Error
	if !errors.As(err, &refusal) || refusal.Code != "host-error" ||
		refusal.Message != "图片识别失败" {
		t.Fatalf("err = %#v", err)
	}
}

func TestHandleCopy(t *testing.T) {
	var got string
	caller := &fakeCaller{
		copyText: func(_ context.Context, text string) error {
			got = text
			return nil
		},
	}
	answer, err := Handle(context.Background(), caller,
		[]byte(`{"action":"copy","entryId":3,"text":"识别结果"}`))
	if err != nil || !answer.OK || got != "识别结果" {
		t.Fatalf("answer = %#v err = %v copied %q", answer, err, got)
	}
}

func TestHandleRedact(t *testing.T) {
	lines := []detect.Line{
		{
			Text: "联系 alice@example.com",
			Box:  detect.Box{X: 0.1, Y: 0.1, Width: 0.8, Height: 0.1},
			Spans: []detect.Span{
				{Text: "联系", Start: 0, Box: detect.Box{X: 0.1, Y: 0.1, Width: 0.15, Height: 0.1}},
				{Text: "alice@example.com", Start: 7, Box: detect.Box{X: 0.3, Y: 0.1, Width: 0.5, Height: 0.1}},
			},
		},
		{
			Text: "password=hunter2",
			Box:  detect.Box{X: 0.1, Y: 0.3, Width: 0.8, Height: 0.1},
			Spans: []detect.Span{
				{Text: "password=hunter2", Start: 0, Box: detect.Box{X: 0.1, Y: 0.3, Width: 0.7, Height: 0.1}},
			},
		},
	}
	caller := &fakeCaller{
		recognizeBoxes: func(_ context.Context, entryID int64) ([]detect.Line, error) {
			if entryID != 9 {
				t.Fatalf("entry = %d", entryID)
			}
			return lines, nil
		},
	}
	answer, err := Handle(context.Background(), caller,
		[]byte(`{"action":"redact","entryId":9}`))
	if err != nil {
		t.Fatal(err)
	}
	if !answer.OK || len(answer.Boxes) != 2 {
		t.Fatalf("answer = %#v", answer)
	}
	if answer.Summary["email"] != 1 || answer.Summary["credential"] != 1 {
		t.Fatalf("summary = %#v", answer.Summary)
	}
	encoded, err := json.Marshal(answer.Boxes[0])
	if err != nil {
		t.Fatal(err)
	}
	var flat map[string]any
	if err := json.Unmarshal(encoded, &flat); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"x", "y", "width", "height", "category"} {
		if _, ok := flat[key]; !ok {
			t.Fatalf("box JSON %s lacks %q", encoded, key)
		}
	}
}

func TestHandleRedactTooManyBoxes(t *testing.T) {
	lines := make([]detect.Line, 0, detect.MaxBoxes+1)
	for index := 0; index <= detect.MaxBoxes; index++ {
		text := fmt.Sprintf("user%d@example.com", index)
		span := detect.Box{X: float64(index) / 8192, Y: 0.5, Width: 0.0001, Height: 0.1}
		lines = append(lines, detect.Line{
			Text:  text,
			Box:   detect.Box{X: 0, Y: 0.5, Width: 1, Height: 0.1},
			Spans: []detect.Span{{Text: text, Start: 0, Box: span}},
		})
	}
	caller := &fakeCaller{
		recognizeBoxes: func(context.Context, int64) ([]detect.Line, error) {
			return lines, nil
		},
	}
	_, err := Handle(context.Background(), caller,
		[]byte(`{"action":"redact","entryId":1}`))
	var refusal *Error
	if !errors.As(err, &refusal) || refusal.Code != "too-many" ||
		refusal.Message != "敏感内容过多，请分区域处理" {
		t.Fatalf("err = %#v", err)
	}
}
