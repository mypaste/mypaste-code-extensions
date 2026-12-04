// The one-sentence answer the card action copies.
//
// A card action has no page: the reader presses it and the host writes the
// result to the clipboard (the runtime's `copy` effect). The summary is that
// result — one line per recognized value, grouped by the rule that found it,
// in the order the reader would read the text.
package extract

import (
	"strings"
)

// maxSummaryLines bounds one answer; a very long text would otherwise copy a
// wall of values the reader did not ask for.
const maxSummaryLines = 20

// Summary renders the recognized values of one scan as one line per value:
//
//	验证码：482913
//	手机号：<number>
//
// Repeated values are named once. An empty answer means the text held nothing
// the rules recognize (including the reader's custom templates).
func Summary(result ScanResult) string {
	seen := make(map[string]bool, len(result.Matches))
	lines := make([]string, 0, len(result.Matches))
	for _, match := range result.Matches {
		key := match.Name + "\x00" + match.Value
		if seen[key] {
			continue
		}
		seen[key] = true
		lines = append(lines, match.Name+"："+match.Value)
		if len(lines) == maxSummaryLines {
			break
		}
	}
	return strings.Join(lines, "\n")
}
