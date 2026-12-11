// Package detect turns the host recognizer's per-line spans into the boxes
// that one-click redaction covers. The host only reports geometry and text; the
// rules for what counts as sensitive live here, on the extension's side.
//
// Everything is conservative on purpose: an ordinary sentence must never be
// painted over. A rule therefore needs a structural signal (an address, a
// checksum, a known key prefix or a key=value assignment) rather than a loose
// substring. Every rule maps its byte range back to the spans the host
// reported; when no span overlaps, the whole line box is the fallback.
package detect

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Box is a normalized rectangle in the original image (top-left origin).
type Box struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Span is one run of a line the host split on whitespace, `=` and `:`.
// Start is the UTF-8 byte offset inside Line.Text.
type Span struct {
	Text  string `json:"text"`
	Start int    `json:"start"`
	Box   Box    `json:"box"`
}

// Line is one recognized line with its best-candidate box and spans.
type Line struct {
	Text  string `json:"text"`
	Box   Box    `json:"box"`
	Spans []Span `json:"spans"`
}

// Category names live in the page's summary. They are stable identifiers, not
// user-facing strings; the page owns the Chinese labels.
const (
	CategoryEmail      = "email"
	CategoryPhone      = "phone"
	CategoryCard       = "card"
	CategoryID         = "id"
	CategorySecret     = "secret"
	CategoryCredential = "credential"
)

// Hit is one detected byte range in a line.
type Hit struct {
	Start    int
	End      int
	Category string
}

// BoxHit is one merged box and the category that first produced it.
type BoxHit struct {
	Box      Box
	Category string
}

// Result is what redaction computes: the final boxes (already merged) and how
// many hits each category found.
type Result struct {
	Boxes   []BoxHit
	Summary map[string]int
}

// MaxBoxes bounds one redaction response. Beyond it the caller refuses the
// whole request rather than silently painting only part of the image.
const MaxBoxes = 4096

// TooMany is returned when the merged boxes exceed MaxBoxes.
type TooMany struct{}

func (TooMany) Error() string { return "敏感内容过多，请分区域处理" }

var (
	emailPattern = regexp.MustCompile(
		`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	mobilePattern = regexp.MustCompile(`1[3-9]\d{9}`)
	intlPattern   = regexp.MustCompile(`\+[1-9]\d{6,14}`)
	telPattern    = regexp.MustCompile(`0\d{2,3}[- ]?\d{7,8}`)
	idPattern     = regexp.MustCompile(
		`[1-9]\d{5}(?:18|19|20)\d{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])\d{3}[\dXx]`)
	secretPattern = regexp.MustCompile(
		`sk-(?:ant-)?[A-Za-z0-9_\-]{16,}` +
			`|github_pat_[A-Za-z0-9_]{20,}` +
			`|gh[pousr]_[A-Za-z0-9]{30,}` +
			`|xox[abprs]-[A-Za-z0-9\-]{10,}` +
			`|(?:AKIA|ASIA)[0-9A-Z]{16}` +
			`|AIza[0-9A-Za-z_\-]{30,}` +
			`|eyJ[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+\.[A-Za-z0-9_\-]+` +
			`|-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)
	assignPattern = regexp.MustCompile(
		`(?i)(^|[^A-Za-z0-9])(password|passwd|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|authorization|cookie)[ \t]*[=:＝：]`)
)

// idWeights and idChecks are the GB 11643 check-digit algorithm.
var (
	idWeights = [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	idChecks  = "10X98765432"
)

// Detect runs every rule over the lines and merges the boxes they land on.
func Detect(lines []Line) (Result, error) {
	var (
		boxes   []BoxHit
		summary = map[string]int{}
	)
	for _, line := range lines {
		for _, hit := range Find(line.Text) {
			summary[hit.Category]++
			for _, box := range hitBoxes(line, hit) {
				boxes = append(boxes, BoxHit{Box: box, Category: hit.Category})
			}
		}
	}
	boxes = mergeBoxes(boxes)
	if len(boxes) > MaxBoxes {
		return Result{}, TooMany{}
	}
	return Result{Boxes: boxes, Summary: summary}, nil
}

// Find returns the sensitive byte ranges of one line. It is exported so the
// rules can be tested without constructing spans.
func Find(text string) []Hit {
	var hits []Hit

	for _, match := range emailPattern.FindAllStringIndex(text, -1) {
		if tokenBounded(text, match[0], match[1]) {
			hits = append(hits, Hit{match[0], match[1], CategoryEmail})
		}
	}

	for _, match := range mobilePattern.FindAllStringIndex(text, -1) {
		if digitBounded(text, match[0], match[1]) {
			hits = append(hits, Hit{match[0], match[1], CategoryPhone})
		}
	}
	for _, match := range intlPattern.FindAllStringIndex(text, -1) {
		if digitBounded(text, match[0], match[1]) {
			hits = append(hits, Hit{match[0], match[1], CategoryPhone})
		}
	}
	for _, match := range telPattern.FindAllStringIndex(text, -1) {
		if digitBounded(text, match[0], match[1]) {
			hits = append(hits, Hit{match[0], match[1], CategoryPhone})
		}
	}

	for _, match := range idPattern.FindAllStringIndex(text, -1) {
		if digitBounded(text, match[0], match[1]) && ValidID(text[match[0]:match[1]]) {
			hits = append(hits, Hit{match[0], match[1], CategoryID})
		}
	}

	for _, match := range secretPattern.FindAllStringIndex(text, -1) {
		if tokenBounded(text, match[0], match[1]) {
			hits = append(hits, Hit{match[0], match[1], CategorySecret})
		}
	}

	hits = append(hits, cardHits(text)...)
	hits = append(hits, assignmentHits(text)...)
	return hits
}

// cardHits finds digit runs with optional single spaces or hyphens and keeps
// the ones that are 13–19 digits long and pass Luhn. A run longer than 19
// digits is not a card, so it is skipped whole instead of truncated.
func cardHits(text string) []Hit {
	var hits []Hit
	for index := 0; index < len(text); {
		if !isDigit(text[index]) {
			index++
			continue
		}
		start := index
		digits := make([]byte, 0, 19)
		for index < len(text) {
			if isDigit(text[index]) {
				digits = append(digits, text[index])
				index++
				continue
			}
			if (text[index] == ' ' || text[index] == '-') &&
				index+1 < len(text) && isDigit(text[index+1]) {
				index++
				continue
			}
			break
		}
		if len(digits) < 13 || len(digits) > 19 {
			continue
		}
		clean := string(digits)
		// An 18-digit run that is a valid resident ID belongs to that rule;
		// Luhn passes often enough on IDs that it must not paint them as cards.
		if len(clean) == 18 && ValidID(clean) {
			continue
		}
		if luhn(clean) {
			hits = append(hits, Hit{start, index, CategoryCard})
		}
	}
	return hits
}

// assignmentHits marks only the value of a recognized key, never the key
// itself. A quoted value is marked inside its quotes; otherwise the value runs
// to the next whitespace or assignment separator. Full-width `＝` and `：` are
// accepted because the recognizer sometimes reports the half-width colon that
// way, in which case the whole text arrives as one span and the box fallback
// covers that span.
func assignmentHits(text string) []Hit {
	var hits []Hit
	for _, match := range assignPattern.FindAllStringSubmatchIndex(text, -1) {
		valueStart := skipInlineSpace(text, match[1])
		if valueStart >= len(text) {
			continue
		}
		start, end := valueRange(text, valueStart)
		if end <= start {
			continue
		}
		hits = append(hits, Hit{start, end, CategoryCredential})
	}
	return hits
}

// valueRange returns the byte interval to paint for one value. A quoted value
// is painted without its quotes; otherwise the value runs to the next
// whitespace or assignment separator.
func valueRange(text string, start int) (int, int) {
	if _, closeQuote, width := quoteAt(text, start); width > 0 {
		for index := start + width; index < len(text); {
			if strings.HasPrefix(text[index:], closeQuote) {
				return start + width, index
			}
			_, size := utf8.DecodeRuneInString(text[index:])
			index += size
		}
		// An unterminated quote falls through to the unquoted rule; masking a
		// little more is safer than leaving the rest of the line readable.
	}
	index := start
	for index < len(text) {
		r, size := utf8.DecodeRuneInString(text[index:])
		if unicode.IsSpace(r) || strings.ContainsRune("=:＝：", r) {
			break
		}
		index += size
	}
	return start, index
}

// quoteAt reports the opening quote at start and the closing quote that pairs
// with it. width is 0 when the byte does not open a quote.
func quoteAt(text string, start int) (open, close string, width int) {
	switch text[start] {
	case '"':
		return `"`, `"`, 1
	case '\'':
		return `'`, `'`, 1
	case '`':
		return "`", "`", 1
	}
	for _, pair := range [...]struct{ open, close string }{
		{"“", "”"},
		{"‘", "’"},
		{"「", "」"},
	} {
		if strings.HasPrefix(text[start:], pair.open) {
			return pair.open, pair.close, len(pair.open)
		}
	}
	return "", "", 0
}

func skipInlineSpace(text string, index int) int {
	for index < len(text) && (text[index] == ' ' || text[index] == '\t') {
		index++
	}
	return index
}

// hitBoxes unions every span the hit overlaps. No overlap means the line's own
// box, which is the host's documented fallback.
func hitBoxes(line Line, hit Hit) []Box {
	var found []Box
	for _, span := range line.Spans {
		spanEnd := span.Start + len(span.Text)
		if span.Start < hit.End && spanEnd > hit.Start {
			found = append(found, span.Box)
		}
	}
	if len(found) == 0 {
		return []Box{line.Box}
	}
	return []Box{unionBoxes(found)}
}

func unionBoxes(boxes []Box) Box {
	left := boxes[0].X
	top := boxes[0].Y
	right := boxes[0].X + boxes[0].Width
	bottom := boxes[0].Y + boxes[0].Height
	for _, box := range boxes[1:] {
		if box.X < left {
			left = box.X
		}
		if box.Y < top {
			top = box.Y
		}
		if box.X+box.Width > right {
			right = box.X + box.Width
		}
		if box.Y+box.Height > bottom {
			bottom = box.Y + box.Height
		}
	}
	if right < left {
		right = left
	}
	if bottom < top {
		bottom = top
	}
	return Box{X: left, Y: top, Width: right - left, Height: bottom - top}
}

// mergeBoxes drops boxes that repeat or sit inside a larger one. It never
// unions two boxes, so distinct hits keep distinct coverage.
func mergeBoxes(boxes []BoxHit) []BoxHit {
	if len(boxes) == 0 {
		return nil
	}
	ordered := make([]BoxHit, len(boxes))
	copy(ordered, boxes)
	sort.SliceStable(ordered, func(i, j int) bool {
		areaI := ordered[i].Box.Width * ordered[i].Box.Height
		areaJ := ordered[j].Box.Width * ordered[j].Box.Height
		if areaI != areaJ {
			return areaI > areaJ
		}
		if ordered[i].Box.Y != ordered[j].Box.Y {
			return ordered[i].Box.Y < ordered[j].Box.Y
		}
		return ordered[i].Box.X < ordered[j].Box.X
	})
	kept := make([]BoxHit, 0, len(ordered))
	for _, hit := range ordered {
		inside := false
		for _, other := range kept {
			if contains(other.Box, hit.Box) {
				inside = true
				break
			}
		}
		if !inside {
			kept = append(kept, hit)
		}
	}
	return kept
}

const epsilon = 1e-9

func contains(outer, inner Box) bool {
	return outer.X <= inner.X+epsilon &&
		outer.Y <= inner.Y+epsilon &&
		outer.X+outer.Width >= inner.X+inner.Width-epsilon &&
		outer.Y+outer.Height >= inner.Y+inner.Height-epsilon
}

// ValidID checks the GB 11643 checksum of an 18-character resident ID.
func ValidID(value string) bool {
	if len(value) != 18 {
		return false
	}
	sum := 0
	for index := 0; index < 17; index++ {
		digit := value[index]
		if !isDigit(digit) {
			return false
		}
		sum += int(digit-'0') * idWeights[index]
	}
	check := value[17]
	if check == 'x' {
		check = 'X'
	}
	return check == idChecks[sum%11]
}

func luhn(digits string) bool {
	sum := 0
	double := false
	for index := len(digits) - 1; index >= 0; index-- {
		value := int(digits[index] - '0')
		if double {
			value *= 2
			if value > 9 {
				value -= 9
			}
		}
		sum += value
		double = !double
	}
	return sum%10 == 0
}

func digitBounded(text string, start, end int) bool {
	if start > 0 && isDigit(text[start-1]) {
		return false
	}
	if end < len(text) && isDigit(text[end]) {
		return false
	}
	// A space or hyphen followed by another digit means this run belongs to a
	// longer separated number such as a grouped card.
	if end+1 < len(text) && (text[end] == ' ' || text[end] == '-') && isDigit(text[end+1]) {
		return false
	}
	if start >= 2 && (text[start-1] == ' ' || text[start-1] == '-') && isDigit(text[start-2]) {
		return false
	}
	return true
}

// tokenBounded keeps a match from being the tail of a longer identifier.
func tokenBounded(text string, start, end int) bool {
	if start > 0 && isTokenByte(text[start-1]) {
		return false
	}
	if end < len(text) && isTokenByte(text[end]) {
		return false
	}
	return true
}

func isTokenByte(value byte) bool {
	return value >= 'A' && value <= 'Z' ||
		value >= 'a' && value <= 'z' ||
		value >= '0' && value <= '9' ||
		value == '_' || value == '-' || value == '.'
}

func isDigit(value byte) bool { return value >= '0' && value <= '9' }
