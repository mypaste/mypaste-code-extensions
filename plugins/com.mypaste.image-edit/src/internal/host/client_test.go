package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// answerWith prepares a client whose incoming stream holds one canned answer.
func answerWith(t *testing.T, result string) (*Client, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	answer := `{"type":"hostCallResult","id":"t1","ok":true,"result":` + result + "}\n"
	input := bytes.NewBufferString(answer)
	output := new(bytes.Buffer)
	return NewClient(input, output), input, output
}

func sentCall(t *testing.T, output *bytes.Buffer) hostCall {
	t.Helper()
	var call hostCall
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &call); err != nil {
		t.Fatalf("call line %q: %v", output.String(), err)
	}
	return call
}

func TestRecognizeSendsRegionToOcrRead(t *testing.T) {
	client, _, output := answerWith(t, `{"text":"你好","lines":2}`)
	recognition, err := client.Recognize(context.Background(), 7,
		&Region{X: 0.25, Y: 0.5, Width: 0.5, Height: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	if recognition.Text != "你好" || recognition.Lines != 2 {
		t.Fatalf("recognition = %#v", recognition)
	}
	call := sentCall(t, output)
	if call.Type != "hostCall" || call.Service != "ocr.read" || call.Method != "recognize" {
		t.Fatalf("call = %#v", call)
	}
	params, err := json.Marshal(call.Params)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"entryId":7`, `"x":0.25`, `"height":0.5`} {
		if !strings.Contains(string(params), want) {
			t.Fatalf("params %s lacks %s", params, want)
		}
	}
}

func TestRecognizeOmitsRegionWhenAbsent(t *testing.T) {
	client, _, output := answerWith(t, `{"text":"all"}`)
	if _, err := client.Recognize(context.Background(), 3, nil); err != nil {
		t.Fatal(err)
	}
	params, err := json.Marshal(sentCall(t, output).Params)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(params), "region") {
		t.Fatalf("params %s carries a region", params)
	}
}

func TestRecognizeBoxesParsesLines(t *testing.T) {
	client, _, output := answerWith(t, `{"lines":[{"text":"a@b.co","box":{"x":0.1,"y":0.2,"width":0.3,"height":0.1},"spans":[{"text":"a@b.co","start":0,"box":{"x":0.1,"y":0.2,"width":0.3,"height":0.1}}]}]}`)
	lines, err := client.RecognizeBoxes(context.Background(), 11)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0].Text != "a@b.co" || len(lines[0].Spans) != 1 {
		t.Fatalf("lines = %#v", lines)
	}
	if call := sentCall(t, output); call.Method != "recognizeBoxes" {
		t.Fatalf("call = %#v", call)
	}
}

func TestCopyTextUsesClipboardWrite(t *testing.T) {
	client, _, output := answerWith(t, `{"copied":true}`)
	if err := client.CopyText(context.Background(), "识别结果"); err != nil {
		t.Fatal(err)
	}
	call := sentCall(t, output)
	if call.Service != "clipboard.write" || call.Method != "write" {
		t.Fatalf("call = %#v", call)
	}
	params, err := json.Marshal(call.Params)
	if err != nil {
		t.Fatal(err)
	}
	if string(params) != `{"text":"识别结果"}` {
		t.Fatalf("params = %s", params)
	}
}

func TestCallReportsHostRefusal(t *testing.T) {
	input := bytes.NewBufferString(
		`{"type":"hostCallResult","id":"t1","ok":false,"error":"未知的宿主服务"}` + "\n")
	client := NewClient(input, new(bytes.Buffer))
	_, err := client.Recognize(context.Background(), 1, nil)
	if err == nil || err.Error() != "未知的宿主服务" {
		t.Fatalf("err = %v", err)
	}
}

func TestCallRejectsForeignAnswer(t *testing.T) {
	input := bytes.NewBufferString(
		`{"type":"hostCallResult","id":"t9","ok":true,"result":null}` + "\n")
	client := NewClient(input, new(bytes.Buffer))
	if _, err := client.Recognize(context.Background(), 1, nil); err == nil {
		t.Fatal("mismatched id accepted")
	}
}

func TestCallBudget(t *testing.T) {
	var answers strings.Builder
	for index := 1; index <= maxCalls+1; index++ {
		answers.WriteString(fmt.Sprintf(
			`{"type":"hostCallResult","id":"t%d","ok":true,"result":{}}`+"\n", index))
	}
	client := NewClient(strings.NewReader(answers.String()), new(bytes.Buffer))
	for index := 0; index < maxCalls; index++ {
		if _, err := client.Recognize(context.Background(), 1, nil); err != nil {
			t.Fatalf("call %d: %v", index, err)
		}
	}
	if _, err := client.Recognize(context.Background(), 1, nil); err == nil {
		t.Fatal("budget not enforced")
	}
}
