package mailparse

// A letter is drawn as blocks, not as one wall of text: the HTML part of a
// message is read into a small, closed vocabulary of paragraphs, headings,
// list items, quotes, code and rules, and every stretch of text says only how
// it looks (bold, italic, link…). The page owns the drawing, so no markup ever
// reaches it — an email cannot style the host, load a remote image or run a
// script through this reader.

import (
	"html"
	"strconv"
	"strings"
)

const (
	// MaxBlocks bounds one letter's layout. A newsletter with a thousand
	// cell-sized paragraphs stops here instead of stalling the reading pane.
	MaxBlocks = 800
)

// Run is one stretch of a block that shares its look. Link is an address the
// page may offer to copy; it is never opened by the page itself.
type Run struct {
	Text      string `json:"text"`
	Bold      bool   `json:"bold,omitempty"`
	Italic    bool   `json:"italic,omitempty"`
	Underline bool   `json:"underline,omitempty"`
	Strike    bool   `json:"strike,omitempty"`
	Code      bool   `json:"code,omitempty"`
	Link      string `json:"link,omitempty"`
}

// Block is one element of the letter's own layout: kind is one of "p", "h1",
// "h2", "h3", "item", "pre", "rule" or "image". Depth is how many quotes it
// sits in; Index and Ordered belong to list items. An image block names what it
// draws: Picture is the Content-ID of a picture the letter carried, Source the
// http(s) address a remote image named. Text keeps the alt text either way.
type Block struct {
	Kind    string `json:"kind"`
	Ordered bool   `json:"ordered,omitempty"`
	Index   int    `json:"index,omitempty"`
	Depth   int    `json:"depth,omitempty"`
	Runs    []Run  `json:"runs,omitempty"`
	Text    string `json:"text,omitempty"`
	Picture string `json:"picture,omitempty"`
	Source  string `json:"source,omitempty"`
}

// htmlBlocks reads the HTML parts of one message into blocks. pictures maps
// every Content-ID the letter carried to its data: URI; an img naming one of
// those draws it, an img naming an http(s) address draws that, and anything
// else stays text.
func htmlBlocks(sources []string, pictures map[string]string) []Block {
	builder := &blockBuilder{pictures: pictures}
	for _, source := range sources {
		builder.read(source)
	}
	builder.flush()
	return builder.blocks
}

// textBlocks lays out a plain-text body: blank lines separate paragraphs, and
// web addresses in the text become links.
func textBlocks(text string) []Block {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	builder := &blockBuilder{}
	depth := 0
	started := false
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t")
		if strings.TrimSpace(trimmed) == "" {
			builder.flush()
			started = false
			continue
		}
		lineDepth := 0
		rest := strings.TrimSpace(trimmed)
		for strings.HasPrefix(rest, ">") {
			lineDepth++
			rest = strings.TrimSpace(strings.TrimPrefix(rest, ">"))
		}
		if !started || lineDepth != depth {
			builder.flush()
			builder.depth = lineDepth
			depth = lineDepth
			started = true
		}
		builder.begin("p")
		if len(builder.runs) > 0 {
			builder.appendRun("\n", builder.styleNow())
		}
		for _, run := range linkRuns(rest) {
			builder.appendRun(run.Text, run)
		}
	}
	builder.flush()
	return builder.blocks
}

// linkRuns splits one line of plain text at the web addresses in it.
func linkRuns(text string) []Run {
	var runs []Run
	for len(text) > 0 {
		at, url := nextLink(text)
		if at < 0 {
			runs = append(runs, Run{Text: text})
			break
		}
		if at > 0 {
			runs = append(runs, Run{Text: text[:at]})
		}
		runs = append(runs, Run{Text: url, Link: url})
		text = text[at+len(url):]
	}
	return runs
}

func nextLink(text string) (int, string) {
	at := strings.Index(text, "https://")
	if http := strings.Index(text, "http://"); http >= 0 && (at < 0 || http < at) {
		at = http
	}
	if at < 0 {
		return -1, ""
	}
	end := at
	for end < len(text) {
		c := text[end]
		if c == ' ' || c == '\t' || c == '\n' || c == '<' || c == '>' || c == '"' {
			break
		}
		end++
	}
	return at, strings.TrimRight(text[at:end], ".,;:!?)]")
}

// --- the HTML reader -------------------------------------------------------

type inlineState struct {
	bold, italic, underline, strike, code int
	link                                  string
}

type openFrame struct {
	name string
	link string
}

type listFrame struct {
	ordered bool
	next    int
}

type blockBuilder struct {
	blocks   []Block
	runs     []Run
	open     bool
	kind     string
	ordered  bool
	index    int
	depth    int
	lists    []listFrame
	frames   []openFrame
	inline   inlineState
	pictures map[string]string
	bytes    int
}

func (b *blockBuilder) full() bool {
	return len(b.blocks) >= MaxBlocks || b.bytes >= MaxTextBytes
}

func (b *blockBuilder) read(source string) {
	lower := strings.ToLower(source)
	for index := 0; index < len(source); {
		if b.full() {
			return
		}
		if strings.HasPrefix(lower[index:], "<!--") {
			end := strings.Index(lower[index+4:], "-->")
			if end < 0 {
				return
			}
			index += 4 + end + 3
			continue
		}
		if source[index] == '<' {
			end := strings.IndexByte(source[index:], '>')
			if end < 0 {
				return
			}
			tag := source[index : index+end+1]
			index += end + 1
			if strings.HasPrefix(tag, "<!") || strings.HasPrefix(tag, "<?") {
				continue
			}
			name := tagName(tag)
			if name == "" {
				continue
			}
			if strings.HasPrefix(strings.TrimSpace(tag), "</") {
				b.closeTag(name)
				continue
			}
			switch name {
			case "script", "style", "head", "title", "noscript", "template",
				"svg", "math", "object", "embed", "iframe", "video", "audio", "canvas":
				// Everything inside is markup for a browser, not words for a
				// reader; skip to the closing tag.
				closing := "</" + name
				at := strings.Index(lower[index:], closing)
				if at < 0 {
					return
				}
				gt := strings.IndexByte(lower[index+at:], '>')
				if gt < 0 {
					return
				}
				index += at + gt + 1
			case "pre":
				b.flush()
				at := strings.Index(lower[index:], "</pre")
				raw := ""
				if at < 0 {
					raw = source[index:]
					index = len(source)
				} else {
					raw = source[index : index+at]
					gt := strings.IndexByte(lower[index+at:], '>')
					if gt < 0 {
						index = len(source)
					} else {
						index += at + gt + 1
					}
				}
				text := strings.TrimSpace(html.UnescapeString(stripTags(raw)))
				if text != "" {
					b.push(Block{Kind: "pre", Text: truncate(text, b), Depth: b.depth})
				}
			default:
				b.openTag(name, tag)
			}
			continue
		}
		next := strings.IndexByte(source[index:], '<')
		text := source[index:]
		if next >= 0 {
			text = source[index : index+next]
			index += next
		} else {
			index = len(source)
		}
		b.addText(html.UnescapeString(text))
	}
}

func (b *blockBuilder) openTag(name, tag string) {
	switch name {
	case "p", "div", "section", "article", "main", "header", "footer",
		"aside", "center", "address", "figure", "figcaption", "dl", "dt", "dd",
		"form", "fieldset", "table", "tbody", "thead", "tfoot", "tr", "td",
		"th", "caption", "body", "html":
		b.flush()
	case "h1", "h2", "h3", "h4", "h5", "h6":
		b.flush()
		level := int(name[1] - '0')
		if level > 3 {
			level = 3
		}
		b.begin("h" + strconv.Itoa(level))
	case "ul":
		b.flush()
		b.lists = append(b.lists, listFrame{next: 1})
	case "ol":
		b.flush()
		start := 1
		if value := attribute(tag, "start"); value != "" {
			if parsed, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && parsed > 0 && parsed < 10000 {
				start = parsed
			}
		}
		b.lists = append(b.lists, listFrame{ordered: true, next: start})
	case "li":
		b.flush()
		if len(b.lists) == 0 {
			b.lists = append(b.lists, listFrame{next: 1})
		}
		top := &b.lists[len(b.lists)-1]
		b.begin("item")
		b.ordered = top.ordered
		b.index = top.next
		top.next++
	case "blockquote":
		b.flush()
		b.depth++
	case "br":
		b.lineBreak()
	case "hr":
		b.flush()
		b.push(Block{Kind: "rule", Depth: b.depth})
	case "img":
		alt := strings.TrimSpace(html.UnescapeString(attribute(tag, "alt")))
		src := attribute(tag, "src")
		if id := cidOf(src); id != "" {
			if _, carried := b.pictures[id]; carried {
				b.flush()
				b.push(Block{Kind: "image", Picture: id, Text: cutRunes(alt, 200), Depth: b.depth})
				return
			}
		}
		if remote := imageAddress(src); remote != "" {
			b.flush()
			b.push(Block{Kind: "image", Source: remote, Text: cutRunes(alt, 200), Depth: b.depth})
			return
		}
		if alt != "" {
			b.addText("[" + alt + "]")
		}
	case "a":
		b.frames = append(b.frames, openFrame{name: "a", link: b.inline.link})
		b.inline.link = cleanLink(attribute(tag, "href"))
	case "b", "strong":
		b.frames = append(b.frames, openFrame{name: name})
		b.inline.bold++
	case "i", "em":
		b.frames = append(b.frames, openFrame{name: name})
		b.inline.italic++
	case "u", "ins":
		b.frames = append(b.frames, openFrame{name: name})
		b.inline.underline++
	case "s", "strike", "del":
		b.frames = append(b.frames, openFrame{name: name})
		b.inline.strike++
	case "code", "kbd", "samp", "tt":
		b.frames = append(b.frames, openFrame{name: name})
		b.inline.code++
	}
}

func (b *blockBuilder) closeTag(name string) {
	switch name {
	case "p", "div", "section", "article", "main", "header", "footer",
		"aside", "center", "address", "figure", "figcaption", "dl", "dt", "dd",
		"form", "fieldset", "table", "tbody", "thead", "tfoot", "tr", "td",
		"th", "caption", "body", "html",
		"h1", "h2", "h3", "h4", "h5", "h6", "li":
		b.flush()
	case "ul", "ol":
		b.flush()
		if len(b.lists) > 0 {
			b.lists = b.lists[:len(b.lists)-1]
		}
	case "blockquote":
		b.flush()
		if b.depth > 0 {
			b.depth--
		}
	default:
		b.closeInline(name)
	}
}

func (b *blockBuilder) closeInline(name string) {
	for len(b.frames) > 0 {
		top := b.frames[len(b.frames)-1]
		b.frames = b.frames[:len(b.frames)-1]
		switch top.name {
		case "a":
			b.inline.link = top.link
		case "b", "strong":
			if b.inline.bold > 0 {
				b.inline.bold--
			}
		case "i", "em":
			if b.inline.italic > 0 {
				b.inline.italic--
			}
		case "u", "ins":
			if b.inline.underline > 0 {
				b.inline.underline--
			}
		case "s", "strike", "del":
			if b.inline.strike > 0 {
				b.inline.strike--
			}
		case "code", "kbd", "samp", "tt":
			if b.inline.code > 0 {
				b.inline.code--
			}
		}
		if top.name == name {
			return
		}
	}
}

// --- runs and blocks -------------------------------------------------------

func (b *blockBuilder) styleNow() Run {
	return Run{
		Bold: b.inline.bold > 0, Italic: b.inline.italic > 0,
		Underline: b.inline.underline > 0, Strike: b.inline.strike > 0,
		Code: b.inline.code > 0, Link: b.inline.link,
	}
}

func (b *blockBuilder) begin(kind string) {
	if b.open {
		return
	}
	b.open = true
	b.kind = kind
	b.ordered = false
	b.index = 0
}

func (b *blockBuilder) addText(text string) {
	text = collapseSpace(text)
	if text == "" {
		return
	}
	if !b.open {
		b.begin("p")
	}
	if len(b.runs) == 0 {
		text = strings.TrimLeft(text, " ")
		if text == "" {
			return
		}
	}
	if last := len(b.runs) - 1; last >= 0 && strings.HasSuffix(b.runs[last].Text, " ") && strings.HasPrefix(text, " ") {
		text = text[1:]
		if text == "" {
			return
		}
	}
	b.appendRun(text, b.styleNow())
}

func (b *blockBuilder) lineBreak() {
	if !b.open {
		b.begin("p")
	}
	b.appendRun("\n", b.styleNow())
}

func (b *blockBuilder) appendRun(text string, style Run) {
	if text == "" {
		return
	}
	b.bytes += len(text)
	if len(b.runs) > 0 {
		last := &b.runs[len(b.runs)-1]
		if last.Bold == style.Bold && last.Italic == style.Italic &&
			last.Underline == style.Underline && last.Strike == style.Strike &&
			last.Code == style.Code && last.Link == style.Link {
			last.Text += text
			return
		}
	}
	run := style
	run.Text = text
	b.runs = append(b.runs, run)
}

func (b *blockBuilder) flush() {
	if !b.open {
		return
	}
	runs := trimRuns(b.runs)
	b.runs = nil
	kind, ordered, index := b.kind, b.ordered, b.index
	b.open = false
	b.kind = ""
	if len(runs) == 0 {
		return
	}
	b.push(Block{Kind: kind, Runs: runs, Depth: b.depth,
		Ordered: ordered && kind == "item", Index: index})
}

func (b *blockBuilder) push(block Block) {
	if b.full() {
		return
	}
	b.blocks = append(b.blocks, block)
}

// trimRuns cuts the spaces and breaks at both ends of a block and drops runs
// that became empty.
func trimRuns(runs []Run) []Run {
	for len(runs) > 0 {
		runs[0].Text = strings.TrimLeft(runs[0].Text, " \n")
		if runs[0].Text != "" {
			break
		}
		runs = runs[1:]
	}
	for len(runs) > 0 {
		last := len(runs) - 1
		runs[last].Text = strings.TrimRight(runs[last].Text, " \n")
		if runs[last].Text != "" {
			break
		}
		runs = runs[:last]
	}
	return runs
}

func truncate(text string, b *blockBuilder) string {
	room := MaxTextBytes - b.bytes
	if room <= 0 {
		return ""
	}
	if len(text) > room {
		text = text[:room]
	}
	b.bytes += len(text)
	return text
}

// collapseSpace turns every run of white space into one space, the way a
// browser lays out HTML.
func collapseSpace(text string) string {
	var out strings.Builder
	space := false
	for _, r := range text {
		switch r {
		case ' ', '\t', '\n', '\r', '\f', '\v', 0xa0:
			space = true
		default:
			if space && out.Len() > 0 {
				out.WriteByte(' ')
			}
			space = false
			out.WriteRune(r)
		}
	}
	if space && out.Len() > 0 {
		out.WriteByte(' ')
	}
	return out.String()
}

// imageAddress keeps only the address of a remote picture the page may load:
// an absolute http or https URL. Every other scheme — javascript:, data:, cid:
// (handled by the caller), file: — is dropped, so an img can never make the
// page run or read anything.
func imageAddress(raw string) string {
	value := strings.TrimSpace(html.UnescapeString(raw))
	lower := strings.ToLower(value)
	for _, prefix := range []string{"http://", "https://"} {
		if strings.HasPrefix(lower, prefix) {
			return cutRunes(value, 1000)
		}
	}
	return ""
}

// cleanLink keeps only addresses a mail reader may offer; anything else —
// javascript:, data:, cid: — is dropped.
func cleanLink(raw string) string {
	value := strings.TrimSpace(html.UnescapeString(raw))
	lower := strings.ToLower(value)
	for _, prefix := range []string{"http://", "https://", "mailto:"} {
		if strings.HasPrefix(lower, prefix) {
			return cutRunes(value, 1000)
		}
	}
	return ""
}
