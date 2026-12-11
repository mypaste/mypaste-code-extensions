// Package ops is the page-facing logic of the image editor's runtime. The
// page sends one JSON payload through the internal command; this package
// validates it, calls the host's closed services and detects what to redact.
// It knows nothing about stdin, stdout or the protocol envelope, so its rules
// can be tested with a fake caller.
package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"strings"

	"github.com/mypaste/com.mypaste.image-edit/src/internal/detect"
	"github.com/mypaste/com.mypaste.image-edit/src/internal/host"
)

// CommandID is the internal, placement-less command the page invokes.
const CommandID = "image-edit.request"

// Region is a normalized rectangle in the original image.
type Region = host.Region

// Payload is the closed JSON shape the page writes into the invoke text.
type Payload struct {
	Action  string  `json:"action"`
	EntryID int64   `json:"entryId,omitempty"`
	Region  *Region `json:"region,omitempty"`
	Text    string  `json:"text,omitempty"`
}

// Caller is the slice of the host client this package needs.
type Caller interface {
	Recognize(ctx context.Context, entryID int64, region *Region) (host.Recognition, error)
	RecognizeBoxes(ctx context.Context, entryID int64) ([]detect.Line, error)
	CopyText(ctx context.Context, text string) error
}

// Box is one redaction box with the category that produced it.
type Box struct {
	detect.Box
	Category string `json:"category"`
}

// Answer is the page-facing success shape. The page reads `ok` from the
// command result, so this stays small and typed.
type Answer struct {
	OK      bool           `json:"ok"`
	Text    string         `json:"text,omitempty"`
	Lines   int            `json:"lines,omitempty"`
	Boxes   []Box          `json:"boxes,omitempty"`
	Summary map[string]int `json:"summary,omitempty"`
}

// Error is a structured refusal. Code is stable for the page; Message is the
// Chinese sentence it shows.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Handle runs one page request.
func Handle(ctx context.Context, caller Caller, raw []byte) (Answer, error) {
	var payload Payload
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return Answer{}, &Error{Code: "bad-json", Message: "请求格式无法识别"}
	}
	switch payload.Action {
	case "ocr":
		return recognize(ctx, caller, payload)
	case "copy":
		if payload.Text == "" {
			return Answer{}, &Error{Code: "empty-text", Message: "没有可复制的文字"}
		}
		if err := caller.CopyText(ctx, payload.Text); err != nil {
			return Answer{}, hostError(err)
		}
		return Answer{OK: true}, nil
	case "redact":
		return redact(ctx, caller, payload)
	case "":
		return Answer{}, &Error{Code: "missing-action", Message: "请求缺少动作"}
	default:
		return Answer{}, &Error{Code: "unknown-action", Message: "不支持的操作"}
	}
}

func recognize(ctx context.Context, caller Caller, payload Payload) (Answer, error) {
	if payload.EntryID <= 0 {
		return Answer{}, &Error{Code: "no-entry", Message: "没有可识别的图片条目"}
	}
	if payload.Region != nil && !validRegion(*payload.Region) {
		return Answer{}, &Error{Code: "bad-region", Message: "识别区域无效"}
	}
	recognition, err := caller.Recognize(ctx, payload.EntryID, payload.Region)
	if err != nil {
		return Answer{}, hostError(err)
	}
	return Answer{OK: true, Text: recognition.Text, Lines: recognition.Lines}, nil
}

func redact(ctx context.Context, caller Caller, payload Payload) (Answer, error) {
	if payload.EntryID <= 0 {
		return Answer{}, &Error{Code: "no-entry", Message: "没有可识别的图片条目"}
	}
	lines, err := caller.RecognizeBoxes(ctx, payload.EntryID)
	if err != nil {
		return Answer{}, hostError(err)
	}
	result, err := detect.Detect(lines)
	if err != nil {
		return Answer{}, &Error{Code: "too-many", Message: err.Error()}
	}
	boxes := make([]Box, 0, len(result.Boxes))
	for _, hit := range result.Boxes {
		boxes = append(boxes, Box{Box: hit.Box, Category: hit.Category})
	}
	return Answer{OK: true, Boxes: boxes, Summary: result.Summary}, nil
}

// validRegion enforces the host's region contract with its documented 1e-9
// tolerance for rounding.
func validRegion(region Region) bool {
	values := []float64{region.X, region.Y, region.Width, region.Height}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	const tolerance = 1e-9
	return region.X >= 0 && region.Y >= 0 &&
		region.X < 1 && region.Y < 1 &&
		region.Width > 0 && region.Height > 0 &&
		region.X+region.Width <= 1+tolerance &&
		region.Y+region.Height <= 1+tolerance
}

// hostError keeps a known host sentence, but an old host that does not know
// this package's methods gets one actionable sentence instead of a protocol
// detail.
func hostError(err error) *Error {
	message := err.Error()
	lower := strings.ToLower(message)
	oldHost := strings.Contains(message, "未知") ||
		strings.Contains(message, "文字识别方法无效") ||
		strings.Contains(message, "文字识别参数无效") ||
		strings.Contains(lower, "unknown") ||
		strings.Contains(lower, "unsupported") ||
		strings.Contains(lower, "does not support") ||
		strings.Contains(lower, "not supported")
	if oldHost {
		return &Error{Code: "host-update", Message: "请更新 MyPaste 后再使用"}
	}
	if message == "" {
		message = "宿主没有完成这次请求"
	}
	return &Error{Code: "host-error", Message: message}
}
