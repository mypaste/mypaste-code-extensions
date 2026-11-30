package mailparse

import (
	"strings"
	"testing"
)

const promoLetter = `<html><head><title>Black Friday</title>
<style>body{margin:0}</style></head><body>
<table width="600"><tr>
<td align="center"><img src="https://cdn.example.com/logo.png" width="120" alt="shop"></td>
<td align="center"><img src="https://cdn.example.com/logo2.png" width="120" alt="shop 2"></td>
<td align="center"><img src="https://cdn.example.com/logo3.png" width="120" alt="shop 3"></td>
</tr><tr><td colspan="3"><h1>Black Friday</h1></td></tr></table>
<p style="margin:0 0 12px">Get a .com for <b>just $3.60</b>.</p>
</body></html>`

func TestADocumentKeepsTheLettersColumns(t *testing.T) {
	document, truncated := Document([]string{promoLetter}, nil, 64<<10)
	if document == "" || truncated {
		t.Fatalf("document = %d bytes, truncated = %v", len(document), truncated)
	}
	for _, want := range []string{"<!doctype html>", `<table width="600">`,
		`<td align="center">`, `<img src="https://cdn.example.com/logo.png"`,
		`<h1>Black Friday</h1>`, `<b>just $3.60</b>`, `style="margin:0 0 12px"`} {
		if !strings.Contains(document, want) {
			t.Errorf("document is missing %s", want)
		}
	}
	if !strings.Contains(document, "body{margin:0}") {
		t.Error("the letter's own style sheet was lost")
	}
	if !strings.Contains(document, "mail-height") || !strings.Contains(document, "max-width:100%") {
		t.Error("the frame's own style and script are missing")
	}
}

func TestADocumentKeepsNoWayToRun(t *testing.T) {
	document, _ := Document([]string{`<body onload="go()">
		<p onclick="go()" style="color:red;background:url(javascript:go())">Hi</p>
		<script>alert(1)</script>
		<img src="x.png" onerror="alert(1)">
		<iframe src="https://example.com"></iframe>
		<svg><script>alert(1)</script></svg>
		<a href="javascript:alert(1)">bad</a>
		<a href="https://example.com/good">good</a>
		<a href="mailto:someone@example.com">mail</a>
		<object data="x.swf"></object>
		<form><input value="x"><button>Go</button></form>
		<style>@import url(https://example.com/theme.css); p{color:blue}</style>
		<style>p{background:url(javascript:go())}</style>
	</body>`}, nil, 64<<10)

	for _, banned := range []string{"onload", "onclick", "onerror", "alert(1)",
		"<script>alert", "<iframe", "<svg", "<object", "<input", "<button",
		"javascript:", "mailto:", "x.swf", "theme.css"} {
		if strings.Contains(document, banned) {
			t.Errorf("document kept %q", banned)
		}
	}
	for _, want := range []string{`href="https://example.com/good"`, "<p", "Hi", "bad", "good", "mail"} {
		if !strings.Contains(document, want) {
			t.Errorf("document lost %q", want)
		}
	}
	if strings.Contains(document, "url(javascript") {
		t.Error("the style attribute with an address survived")
	}
	// A sheet with an address drops whole; a sheet with an import keeps its
	// own rules and loses only the fetch.
	if !strings.Contains(document, "p{color:blue}") {
		t.Error("the letter's style rules were lost")
	}
	if !strings.Contains(document, "mail-link") {
		t.Error("the frame's link handling is missing")
	}
}

func TestADocumentDrawsAnInlinePictureFromItsBytes(t *testing.T) {
	pictures := []Picture{{ID: "logo@example.com", URI: "data:image/png;base64,AAAA"}}
	document, _ := Document([]string{`<p><img src="cid:logo@example.com" alt="logo"></p>`}, pictures, 64<<10)
	if !strings.Contains(document, `src="data:image/png;base64,AAAA"`) {
		t.Fatalf("document did not inline the picture: %s", document)
	}
	missing, _ := Document([]string{`<p><img src="cid:other@example.com" alt="logo"></p>`}, pictures, 64<<10)
	if strings.Contains(missing, "cid:") {
		t.Error("an unresolved cid address reached the document")
	}
	if !strings.Contains(missing, `alt="logo"`) {
		t.Error("the unresolved picture lost its alt text")
	}
}

func TestADocumentStopsAtItsBudget(t *testing.T) {
	var letter strings.Builder
	letter.WriteString("<table><tr><td>")
	for i := 0; i < 4000; i++ {
		letter.WriteString("<p>line of a very long letter</p>")
	}
	letter.WriteString("</td></tr></table>")
	document, truncated := Document([]string{letter.String()}, nil, 32<<10)
	if !truncated {
		t.Fatal("a letter four times the budget was not truncated")
	}
	if len(document) > 32<<10 {
		t.Errorf("document = %d bytes, budget 32768", len(document))
	}
	if !strings.Contains(document, "只显示了前一部分") {
		t.Error("the document does not say it was cut")
	}
	if !strings.HasSuffix(document, "</body></html>") {
		t.Error("the document is not closed")
	}
}

func TestADocumentNeedsWords(t *testing.T) {
	if document, _ := Document([]string{"<div><span></span></div>"}, nil, 64<<10); document != "" {
		t.Errorf("an empty letter became a document: %q", document)
	}
	if document, _ := Document([]string{"<p>hello</p>"}, nil, 0); document != "" {
		t.Error("a budget below the minimum still built a document")
	}
}

func TestExtractDocumentCarriesTheLetterAndExtractDoesNot(t *testing.T) {
	contentType := `text/html; charset="utf-8"`
	body := []byte(promoLetter)
	extracted := ExtractDocument(contentType, "", body)
	if extracted.HTML == "" {
		t.Fatal("ExtractDocument did not build the document")
	}
	if extracted.Text != "" {
		t.Errorf("the document answer also carried %d bytes of text", len(extracted.Text))
	}
	if len(extracted.Blocks) == 0 {
		t.Error("the document answer lost the blocks a translation draws")
	}
	light := Extract(contentType, "", body)
	if light.HTML != "" {
		t.Error("the preview build carried a document")
	}
	if light.Text == "" {
		t.Error("the preview build lost its text")
	}
}
