package mailparse

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func encoded(charset string, data []byte) string {
	return "=?" + charset + "?B?" + base64.StdEncoding.EncodeToString(data) + "?="
}

func TestDecodeHeaderDecodesEncodedWordsAndGBK(t *testing.T) {
	gbkName := []byte{0xC4, 0xE3, 0xBA, 0xC3} // 你好
	raw := []byte("From: =?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte("张三")) +
		"?= <zhang@example.com>\r\n" +
		"To: someone@example.com\r\n" +
		"Subject: " + encoded("gb2312", gbkName) + "\r\n" +
		"Date: Tue, 25 Nov 2025 10:00:00 +0800\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: quoted-printable\r\n\r\n")
	header, err := DecodeHeader(raw)
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	if header.Subject != "你好" {
		t.Errorf("subject = %q, want 你好", header.Subject)
	}
	if header.From.Name != "张三" || header.From.Address != "zhang@example.com" {
		t.Errorf("from = %+v", header.From)
	}
	if len(header.To) != 1 || header.To[0].Address != "someone@example.com" {
		t.Errorf("to = %+v", header.To)
	}
	if got := header.Date.Format(time.RFC3339); got != "2025-11-25T10:00:00+08:00" {
		t.Errorf("date = %s", got)
	}
	if header.Encoding != "quoted-printable" {
		t.Errorf("encoding = %q", header.Encoding)
	}
}

func TestDecodeHeaderFallsBackForMissingSubject(t *testing.T) {
	header, err := DecodeHeader([]byte("From: a@example.com\r\n\r\n"))
	if err != nil {
		t.Fatalf("DecodeHeader: %v", err)
	}
	if header.Subject != "（无主题）" {
		t.Errorf("subject = %q", header.Subject)
	}
}

func TestExtractQuotedPrintable(t *testing.T) {
	body := []byte("Hello =E4=BD=A0=E5=A5=BD\r\n\r\nworld")
	extracted := Extract("text/plain; charset=utf-8", "quoted-printable", body)
	if extracted.Text != "Hello 你好\n\nworld" {
		t.Errorf("text = %q", extracted.Text)
	}
}

func TestExtractPlainGBKWithoutCharset(t *testing.T) {
	body := []byte{0xC4, 0xE3, 0xBA, 0xC3, '\r', '\n', 'h', 'i'}
	extracted := Extract("text/plain", "", body)
	if !strings.Contains(extracted.Text, "你好") {
		t.Errorf("text = %q", extracted.Text)
	}
}

func TestExtractHTMLBecomesTextWithLinks(t *testing.T) {
	body := []byte("<html><body><p>Hi <b>there</b></p>" +
		`<a href="https://example.com/x">Link</a>` +
		"<script>bad()</script><style>p{color:red}</style>" +
		"<ul><li>One</li><li>Two</li></ul></body></html>")
	extracted := Extract("text/html; charset=utf-8", "", body)
	if !strings.Contains(extracted.Text, "Hi there") {
		t.Errorf("text = %q", extracted.Text)
	}
	if !strings.Contains(extracted.Text, "• One") {
		t.Errorf("list item missing: %q", extracted.Text)
	}
	if strings.Contains(extracted.Text, "bad()") || strings.Contains(extracted.Text, "color:red") {
		t.Errorf("script or style leaked: %q", extracted.Text)
	}
	if len(extracted.Links) != 1 || extracted.Links[0].URL != "https://example.com/x" ||
		extracted.Links[0].Text != "Link" {
		t.Errorf("links = %+v", extracted.Links)
	}
}

func TestExtractMultipartAlternativePrefersPlain(t *testing.T) {
	body := []byte("--b\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
		"plain body\r\n" +
		"--b\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n\r\n" +
		"<p>html body</p>\r\n" +
		"--b--\r\n")
	extracted := Extract("multipart/alternative; boundary=b", "", body)
	if extracted.Text != "plain body" {
		t.Errorf("text = %q", extracted.Text)
	}
}

func TestExtractMultipartTruncatedBase64(t *testing.T) {
	body := []byte("--b\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" +
		"aGVsbG\r\n")
	extracted := Extract("multipart/mixed; boundary=b", "", body)
	if !strings.HasPrefix(extracted.Text, "hel") {
		t.Errorf("text = %q", extracted.Text)
	}
}

func TestExtractAttachmentName(t *testing.T) {
	name := encoded("utf-8", []byte("报告.pdf"))
	body := []byte("--b\r\n" +
		"Content-Type: text/plain\r\n\r\n" +
		"see attached\r\n" +
		"--b\r\n" +
		"Content-Type: application/pdf; name=\"" + name + "\"\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"Content-Disposition: attachment; filename=\"" + name + "\"\r\n\r\n" +
		"JVBERi0=\r\n" +
		"--b--\r\n")
	extracted := Extract("multipart/mixed; boundary=b", "", body)
	if extracted.Text != "see attached" {
		t.Errorf("text = %q", extracted.Text)
	}
	if len(extracted.Attachments) != 1 {
		t.Fatalf("attachments = %+v", extracted.Attachments)
	}
	attachment := extracted.Attachments[0]
	if attachment.Name != "报告.pdf" || attachment.MIME != "application/pdf" || attachment.Size != 6 {
		t.Errorf("attachment = %+v", attachment)
	}
}

func TestPreviewCollapsesAndCuts(t *testing.T) {
	preview := Preview("text/plain; charset=utf-8", "", []byte("  first\n\n second\t third  "))
	if preview != "first second third" {
		t.Errorf("preview = %q", preview)
	}
	long := Preview("text/plain", "", []byte(strings.Repeat("字", 400)))
	if len([]rune(long)) != MaxPreviewRunes+1 { // the ellipsis
		t.Errorf("long preview has %d runes", len([]rune(long)))
	}
}

func TestExtractBinaryIsNotText(t *testing.T) {
	extracted := Extract("application/octet-stream", "", []byte("%PDF-1.7\x00\x01"))
	if extracted.Text != "" {
		t.Errorf("text = %q", extracted.Text)
	}
}

func TestCollapseKeepsOneBlankLine(t *testing.T) {
	if got := collapse("a\n\n\n\nb\n"); got != "a\n\nb" {
		t.Errorf("collapse = %q", got)
	}
}
