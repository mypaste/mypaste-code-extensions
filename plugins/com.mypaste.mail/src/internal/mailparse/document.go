package mailparse

// A letter's HTML is its own design: a newsletter puts its logo, its three
// product cards and its footer columns in tables, and a reader that only keeps
// paragraphs loses exactly that. The page shows such a letter as one document
// of its own, built here: a from-spec parse of the letter's HTML, an allowlist
// rebuild of it, and a fixed frame style and measuring script around it.
//
// Nothing the letter wrote survives as markup: every element and attribute is
// named in a list below, every address is checked, and a tag the parser does
// not know is unwrapped to its words. The page draws the result inside a
// sandboxed frame that runs no script of the letter's, so a miss here costs a
// stray attribute, not a way into the reader.

import (
	"bytes"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	// MinDocumentBytes is the smallest document worth sending: below this a
	// letter reads better as blocks than as a frame cut off mid-word.
	MinDocumentBytes = 24 << 10
	// MaxInlinePictureBytes is how much of a document may be the letter's own
	// pictures, encoded as data: URIs. The rest is the letter's own words.
	MaxInlinePictureBytes = 96 << 10
	// maxInlinePicture is the largest single inline picture the document
	// carries; a bigger one is named by its alt text instead.
	maxInlinePicture = 64 << 10
	// maxStyleAttribute bounds one inline style. A letter that needs more than
	// this is not laying out, it is carrying a payload.
	maxStyleAttribute = 4000
	// maxDocumentStyle bounds one style element. A newsletter's style sheet is
	// a few kilobytes; a bigger one is not laying out either.
	maxDocumentStyle = 64 << 10
)

// importRule matches an @import at-rule, with its arguments, up to the end of
// the statement.
var importRule = regexp.MustCompile(`(?is)@(?:import|charset)[^;{}]*;?`)

// allowedDocumentTags is the closed list of elements the document may carry.
// They are the shapes mail is written in: paragraphs, headings, lists, tables,
// pictures and their decorations. Anything else is unwrapped.
var allowedDocumentTags = map[string]bool{
	"html": true, "body": true, "div": true, "span": true, "p": true,
	"a": true, "img": true, "table": true, "thead": true, "tbody": true,
	"tfoot": true, "tr": true, "td": true, "th": true, "caption": true,
	"colgroup": true, "col": true, "ul": true, "ol": true, "li": true,
	"dl": true, "dt": true, "dd": true, "h1": true, "h2": true, "h3": true,
	"h4": true, "h5": true, "h6": true, "blockquote": true, "pre": true,
	"code": true, "kbd": true, "samp": true, "var": true, "hr": true,
	"br": true, "wbr": true, "strong": true, "b": true, "em": true,
	"i": true, "u": true, "s": true, "strike": true, "del": true,
	"ins": true, "small": true, "big": true, "sub": true, "sup": true,
	"center": true, "font": true, "figure": true, "figcaption": true,
	"section": true, "article": true, "header": true, "footer": true,
	"main": true, "aside": true, "address": true, "mark": true,
	"abbr": true, "cite": true, "q": true, "time": true, "label": true,
}

// droppedDocumentTags is the closed list whose *contents* are dropped with the
// element: they are either executable, a second document, or a raw text
// container the parser would otherwise hand back as markup.
var droppedDocumentTags = map[string]bool{
	"script": true, "iframe": true, "frame": true,
	"frameset": true, "object": true, "embed": true, "applet": true,
	"svg": true, "math": true, "video": true, "audio": true,
	"canvas": true, "source": true, "track": true, "input": true,
	"button": true, "select": true, "option": true, "optgroup": true,
	"textarea": true, "template": true, "noscript": true, "link": true,
	"meta": true, "base": true, "title": true, "head": true,
	"param": true, "map": true, "area": true, "marquee": true,
	"blink": true, "plaintext": true, "xmp": true, "noembed": true,
	"noframes": true, "dialog": true, "slot": true, "portal": true,
}

// allowedDocumentAttrs is the closed list of attributes the document may
// carry. The presentation ones are what mail layouts are written in; the
// addressing ones are checked below. Nothing starting with "on" survives,
// because every one of them is a handler.
var allowedDocumentAttrs = map[string]bool{
	"style": true, "class": true, "id": true, "title": true, "dir": true,
	"lang": true, "align": true, "valign": true, "bgcolor": true,
	"border": true, "cellpadding": true,
	"cellspacing": true, "colspan": true, "rowspan": true, "color": true,
	"face": true, "size": true, "width": true, "height": true,
	"start": true, "type": true, "span": true, "summary": true,
	"src": true, "href": true, "alt": true,
}

// documentStyle is the frame's own style, written here and never by a letter.
// The document is light paper, like the client it comes from; images shrink to
// the frame instead of pushing it sideways; the words wrap.
const documentStyle = `html{color-scheme:light;-webkit-text-size-adjust:100%}` +
	`body{margin:0;padding:0;background:#fff;color:#1c1c21;` +
	`font:13px/1.55 -apple-system,BlinkMacSystemFont,"SF Pro Text","PingFang SC",system-ui,sans-serif;` +
	`overflow-wrap:break-word;word-wrap:break-word}` +
	`img{max-width:100%;height:auto;border:0}` +
	`table{max-width:100%}` +
	`a{color:#2563c9}` +
	`pre{white-space:pre-wrap}`

// documentScript reports the document's own height to the page that frames it
// and turns a click on a link into a message, so a letter never navigates its
// own frame away. It reads nothing from the letter and sends nothing else.
const documentScript = `(function(){` +
	`function size(){parent.postMessage({m:"mail-height",h:Math.ceil(document.documentElement.scrollHeight)},"*")}` +
	`function fit(){var root=document.documentElement;root.style.zoom="";` +
	`var wide=root.scrollWidth,view=root.clientWidth;` +
	`if(wide>view+1){var scale=Math.max(view/wide,0.55);if(scale<0.999){root.style.zoom=String(scale)}}` +
	`size()}` +
	`addEventListener("load",fit);` +
	`addEventListener("resize",fit);` +
	`document.addEventListener("load",fit,true);` +
	`document.addEventListener("click",function(e){` +
	`var a=e.target&&e.target.closest?e.target.closest("a[href]"):null;` +
	`if(!a)return;e.preventDefault();parent.postMessage({m:"mail-link",u:a.href},"*")},true);` +
	`if(window.ResizeObserver){new ResizeObserver(size).observe(document.documentElement)}` +
	`fit()})()`

// Document builds the one document a letter is drawn as. sources are the
// letter's HTML parts in order; pictures are its inline parts, already encoded.
// budget bounds the document's own bytes, pictures included. The second result
// reports that the budget cut the letter short.
func Document(sources []string, pictures []Picture, budget int) (string, bool) {
	if budget < MinDocumentBytes {
		return "", false
	}
	builder := &documentBuilder{
		budget:   budget - 2<<10,
		pictures: make(map[string]string, len(pictures)),
		inline:   MaxInlinePictureBytes,
	}
	for _, picture := range pictures {
		id := normalizeContentID(picture.ID)
		if id == "" || picture.URI == "" {
			continue
		}
		builder.pictures[id] = picture.URI
	}
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	for _, source := range sources {
		if strings.TrimSpace(source) == "" {
			continue
		}
		nodes, err := html.ParseFragment(strings.NewReader(source),
			&html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body})
		if err != nil {
			continue
		}
		for _, node := range nodes {
			builder.copyNode(body, node)
		}
	}
	if !builder.hasContent(body) {
		return "", false
	}
	var content bytes.Buffer
	for child := body.FirstChild; child != nil; child = child.NextSibling {
		if err := html.Render(&content, child); err != nil {
			return "", false
		}
	}
	truncated := false
	markup := content.Bytes()
	if len(markup) > builder.budget {
		markup = markup[:lastTagEnd(markup, builder.budget)]
		truncated = true
	}
	var document strings.Builder
	document.WriteString("<!doctype html><html><head><meta charset=\"utf-8\"><style>")
	document.WriteString(documentStyle)
	document.WriteString("</style></head><body>")
	document.Write(markup)
	document.WriteString("<script>")
	document.WriteString(documentScript)
	document.WriteString("</script>")
	if truncated {
		document.WriteString(`<p style="margin:16px 0 0;color:#7a7a85;font-size:12px">（这封邮件很长，这里只显示了前一部分。）</p>`)
	}
	document.WriteString("</body></html>")
	return document.String(), truncated
}

// documentBuilder copies one parsed letter into the document's vocabulary.
type documentBuilder struct {
	budget   int               // bytes left for the whole document
	pictures map[string]string // normalized Content-ID -> data: URI
	inline   int               // bytes left for the letter's own pictures
}

// copyInto appends the sanitized copy of src's children to dst.
func (b *documentBuilder) copyInto(dst, src *html.Node) {
	for child := src.FirstChild; child != nil; child = child.NextSibling {
		b.copyNode(dst, child)
	}
}

// copyNode appends the sanitized copy of one node to dst.
func (b *documentBuilder) copyNode(dst, child *html.Node) {
	switch child.Type {
	case html.TextNode:
		dst.AppendChild(&html.Node{Type: html.TextNode, Data: child.Data})
	case html.ElementNode:
		name := strings.ToLower(child.Data)
		if name == "style" {
			b.styleElement(dst, child)
			return
		}
		if droppedDocumentTags[name] {
			return
		}
		if !allowedDocumentTags[name] {
			b.copyInto(dst, child)
			return
		}
		element := &html.Node{Type: html.ElementNode, Data: name, DataAtom: atom.Lookup([]byte(name))}
		b.attributes(element, name, child)
		dst.AppendChild(element)
		b.copyInto(element, child)
	}
}

// styleElement keeps the letter's style sheet, without its addresses. Mail
// lays out in style sheets as much as in attributes — a pill button, a media
// query — and a reader that drops them shows a different letter. The sheet is
// text only: no import, no script address, no binding; a sheet that carries
// one is dropped whole.
func (b *documentBuilder) styleElement(dst, src *html.Node) {
	var text strings.Builder
	for child := src.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.TextNode {
			text.WriteString(child.Data)
		}
	}
	css := documentCSS(text.String())
	if css == "" {
		return
	}
	style := &html.Node{Type: html.ElementNode, Data: "style", DataAtom: atom.Style}
	style.AppendChild(&html.Node{Type: html.TextNode, Data: css})
	dst.AppendChild(style)
}

// documentCSS cleans one style sheet. The import rules are removed (they fetch
// a sheet this reader never reads) and any remaining address or binding drops
// the whole sheet.
func documentCSS(css string) string {
	if len(css) > maxDocumentStyle {
		return ""
	}
	css = importRule.ReplaceAllString(css, "")
	lower := strings.ToLower(css)
	for _, word := range []string{"expression(", "javascript:", "vbscript:", "-moz-binding", "behavior:", "</style", "\\"} {
		if strings.Contains(lower, word) {
			return ""
		}
	}
	return strings.TrimSpace(css)
}

// attributes keeps the presentation of one element, never its behavior.
func (b *documentBuilder) attributes(element *html.Node, name string, src *html.Node) {
	for _, attr := range src.Attr {
		key := strings.ToLower(attr.Key)
		if strings.HasPrefix(key, "on") || !allowedDocumentAttrs[key] {
			continue
		}
		value := attr.Val
		switch key {
		case "href":
			value = documentURL(value, false)
		case "src":
			if name != "img" {
				continue
			}
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "cid:") {
				value = b.picture(value)
			} else {
				value = documentURL(value, true)
			}
		case "style":
			value = documentStyleAttribute(value)
		}
		if value == "" {
			continue
		}
		element.Attr = append(element.Attr, html.Attribute{Key: key, Val: value})
	}
}

// picture resolves a cid: address to the bytes the letter carried, while the
// inline budget lasts. An empty answer leaves the element to its alt text.
func (b *documentBuilder) picture(reference string) string {
	uri := b.pictures[cidOf(reference)]
	if uri == "" || len(uri) > maxInlinePicture || len(uri) > b.inline {
		return ""
	}
	b.inline -= len(uri)
	return uri
}

// hasContent reports whether the sanitized body carries a word or a picture;
// an empty one is better drawn as the letter's plain text.
func (b *documentBuilder) hasContent(node *html.Node) bool {
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.TextNode && strings.TrimSpace(child.Data) != "" {
			return true
		}
		if child.Type == html.ElementNode {
			if child.Data == "img" || b.hasContent(child) {
				return true
			}
		}
	}
	return false
}

// documentURL names the addresses a document may point at. A letter can point
// out to the web, and a picture may be carried inline; everything else — a
// scheme the browser would run, a file on this machine — is dropped.
func documentURL(raw string, image bool) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return value
	}
	if strings.HasPrefix(value, "//") {
		return "https:" + value
	}
	if image && strings.HasPrefix(lower, "data:image/") {
		return value
	}
	return ""
}

// documentStyleAttribute keeps an inline style that only lays out. The words
// that would make it an address or a binding drop the whole declaration.
func documentStyleAttribute(style string) string {
	if len(style) > maxStyleAttribute {
		return ""
	}
	lower := strings.ToLower(style)
	for _, word := range []string{"expression(", "javascript:", "vbscript:", "-moz-binding", "behavior:", "@import", "\\"} {
		if strings.Contains(lower, word) {
			return ""
		}
	}
	return style
}

// lastTagEnd is the index just past the last complete tag before limit; cut
// there, the browser closes what the letter left open.
func lastTagEnd(markup []byte, limit int) int {
	if limit > len(markup) {
		limit = len(markup)
	}
	if at := bytes.LastIndexByte(markup[:limit], '>'); at >= 0 {
		return at + 1
	}
	return 0
}
