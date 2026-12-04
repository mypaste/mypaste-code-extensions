// Package mailparse turns the headers and the MIME body IMAP hands back into
// the few things the reading page draws: who sent it, the subject, one plain
// text body, the links inside it, and the attachment names.
//
// Messages in the wild are often truncated (the runtime caps a body) and often
// encoded with a Chinese charset. Every path here is tolerant: a broken part is
// skipped, a partial quoted-printable tail is kept, and the reader still gets
// what could be read.
package mailparse

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	// MaxTextBytes is the most decoded text one message may carry to the
	// page. The host's invoke answer is bounded separately; this keeps a
	// newsletter under a size the reading pane can draw without a spinner.
	MaxTextBytes = 192 << 10
	// MaxLinks and MaxAttachments keep the footer of the reading pane finite.
	MaxLinks       = 40
	MaxAttachments = 20
	// MaxPreviewRunes is the length of the one-line snippet in the list.
	MaxPreviewRunes = 120
	// MaxSubjectRunes bounds one decoded subject.
	MaxSubjectRunes = 300
)

// Address is one mail address, decoded.
type Address struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address"`
}

// Header is the part of a message the list needs.
type Header struct {
	From        Address
	To          []Address
	Subject     string
	Date        time.Time
	MessageID   string
	ContentType string
	Encoding    string
}

// Link is one web address found in a message body.
type Link struct {
	Text string `json:"text,omitempty"`
	URL  string `json:"url"`
}

// Attachment is one file the message carries. This reader names it and its
// size; it does not download it.
type Attachment struct {
	Name string `json:"name"`
	Size int    `json:"size,omitempty"`
	MIME string `json:"mime,omitempty"`
}

// Body is what the reading pane draws. Blocks is the letter's own layout when
// it has one; Text is the flattened words, kept for the list snippet and for
// letters that are plain text only. Pictures are the inline parts the letter
// carried, each as a data: URI the page draws without fetching.
type Body struct {
	Text        string       `json:"text"`
	Blocks      []Block      `json:"blocks,omitempty"`
	Links       []Link       `json:"links,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	Pictures    []Picture    `json:"pictures,omitempty"`
	// HTML is the letter as one self-contained document — its own layout,
	// rebuilt from an allowlist (see Document). When it is present, Text and
	// Pictures are not: the document already carries the words and the
	// inline pictures it could fit.
	HTML string `json:"html,omitempty"`
}

// AnswerBudget is the most one letter's answer may weigh, in the bytes the
// runtime writes. The host admits a response of the configured text ceiling
// plus its envelope slack (320 KiB at the default); the document and the
// blocks share that room, and the document is given what the blocks left.
const AnswerBudget = 280 << 10

// DecodeHeader reads one header block (the bytes IMAP returns for
// BODY[HEADER.FIELDS ...]).
func DecodeHeader(raw []byte) (Header, error) {
	reader := textproto.NewReader(bufio.NewReader(bytes.NewReader(raw)))
	values, err := reader.ReadMIMEHeader()
	if err != nil && len(values) == 0 {
		return Header{}, errors.New("邮件头无法读取")
	}
	header := Header{
		Subject:     decodeText(values.Get("Subject")),
		ContentType: values.Get("Content-Type"),
		Encoding:    values.Get("Content-Transfer-Encoding"),
		MessageID:   strings.TrimSpace(values.Get("Message-Id")),
	}
	if header.Subject == "" {
		header.Subject = "（无主题）"
	}
	header.Subject = cutRunes(header.Subject, MaxSubjectRunes)
	if date, err := mail.ParseDate(strings.TrimSpace(values.Get("Date"))); err == nil {
		header.Date = date
	}
	if from := parseAddresses(values.Get("From")); len(from) > 0 {
		header.From = from[0]
	}
	header.To = parseAddresses(values.Get("To"))
	return header, nil
}

// DecodeMessage reads a whole RFC 822 message (headers included) when one is
// at hand. The runtime fetches the header and the text separately, so the
// reading path normally calls DecodeHeader and Extract.
func DecodeMessage(raw []byte) (Header, Body, error) {
	message, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return Header{}, Body{}, errors.New("邮件无法读取")
	}
	header, err := DecodeHeader([]byte(rawHeader(message)))
	if err != nil {
		return Header{}, Body{}, err
	}
	body, _ := io.ReadAll(io.LimitReader(message.Body, MaxTextBytes*2))
	return header, Extract(header.ContentType, header.Encoding, body), nil
}

func rawHeader(message *mail.Message) string {
	var builder strings.Builder
	for key, values := range message.Header {
		for _, value := range values {
			builder.WriteString(key)
			builder.WriteString(": ")
			builder.WriteString(value)
			builder.WriteString("\r\n")
		}
	}
	builder.WriteString("\r\n")
	return builder.String()
}

// Extract walks the MIME tree of the body the runtime fetched. contentType and
// transferEncoding are the top-level header values; the body bytes are the raw
// content after those headers (IMAP's BODY[TEXT]), possibly truncated.
func Extract(contentType, transferEncoding string, body []byte) Body {
	return extract(contentType, transferEncoding, body, false)
}

// ExtractDocument is Extract plus the letter as the one document the reading
// pane shows inside its frame. It is the message answer's build: the list
// snippet and the preview keep the lighter Extract.
func ExtractDocument(contentType, transferEncoding string, body []byte) Body {
	return extract(contentType, transferEncoding, body, true)
}

func extract(contentType, transferEncoding string, body []byte, withDocument bool) Body {
	collector := &collector{}
	walk(contentType, transferEncoding, body, 0, collector)
	text := collapse(strings.Join(collector.plain, "\n"))
	if strings.TrimSpace(text) == "" {
		// The HTML parts were already read as text while walking, and their
		// links are already in the collector.
		text = collapse(strings.Join(collector.html, "\n"))
	}
	extracted := Body{
		Text:        cutBytes(text, MaxTextBytes),
		Links:       collector.links,
		Attachments: collector.attachments,
	}
	if len(collector.htmlSources) > 0 {
		extracted.Blocks = htmlBlocks(collector.htmlSources, collector.pictureTable())
	} else if strings.TrimSpace(extracted.Text) != "" {
		extracted.Blocks = textBlocks(extracted.Text)
	}
	if withDocument && len(collector.htmlSources) > 0 {
		// The document carries the same words the blocks do, so it is given
		// what the rest of the answer left. The blocks stay: the reader draws
		// them when a translation is turned on for this letter.
		room := AnswerBudget - answerSize(Body{
			Blocks: extracted.Blocks, Links: extracted.Links,
			Attachments: extracted.Attachments,
		})
		if document, _ := Document(collector.htmlSources, collector.pictureList(), room); document != "" {
			extracted.HTML = document
			extracted.Text = ""
			extracted.Pictures = nil
			return extracted
		}
	}
	collector.attachPictures(&extracted)
	return extracted
}

// answerSize is how many bytes value takes on the answer line. The encoder
// writes JSON with its HTML escaping off, here and in the runtime, so a letter
// full of tags is measured by its own size and not by its escapes.
func answerSize(value Body) int {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return AnswerBudget
	}
	return buffer.Len()
}

// Preview is the one-line snippet for a list row. It reads the same partial
// body the list fetch asked for, so it is best-effort by design: a broken or
// half-transferred part yields an empty snippet rather than an error.
func Preview(contentType, transferEncoding string, body []byte) string {
	if len(body) == 0 {
		return ""
	}
	extracted := Extract(contentType, transferEncoding, body)
	line := strings.Join(strings.Fields(extracted.Text), " ")
	return cutRunes(line, MaxPreviewRunes)
}

// --- MIME walk ------------------------------------------------------------

type collector struct {
	plain       []string
	html        []string
	htmlSources []string
	links       []Link
	linkURLs    map[string]bool
	attachments []Attachment
	pictures    []picture
	pictureIDs  map[string]bool
	bytes       int
}

func (c *collector) addLink(link Link) {
	if c.linkURLs == nil {
		c.linkURLs = map[string]bool{}
	}
	if link.URL == "" || c.linkURLs[link.URL] || len(c.links) >= MaxLinks {
		return
	}
	c.linkURLs[link.URL] = true
	c.links = append(c.links, link)
}

func (c *collector) addLinks(links []Link) {
	for _, link := range links {
		c.addLink(link)
	}
}

func walk(contentType, transferEncoding string, body []byte, depth int, out *collector) {
	if depth > 12 || out.bytes >= MaxTextBytes*2 {
		return
	}
	mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(contentType))
	if err != nil || mediaType == "" {
		mediaType = "text/plain"
	}
	mediaType = strings.ToLower(mediaType)
	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return
		}
		for _, part := range splitMultipart(body, boundary) {
			partHeader, partBody := splitPart(part)
			if partHeader == nil {
				continue
			}
			partType := partHeader.Get("Content-Type")
			partEncoding := partHeader.Get("Content-Transfer-Encoding")
			disposition, dispositionParams, _ := mime.ParseMediaType(partHeader.Get("Content-Disposition"))
			name := dispositionParams["filename"]
			if name == "" {
				_, typeParams, _ := mime.ParseMediaType(partType)
				name = typeParams["name"]
			}
			name = decodeText(name)
			isAttachment := strings.EqualFold(disposition, "attachment") || name != ""
			decoded, size := decodeTransfer(partBody, partEncoding)
			// An image the HTML part refers to by Content-ID is the letter's
			// own picture, not a file to list — even when it carries a file
			// name, as most mail clients give inline pictures one. Its bytes
			// stay out of the text budget so a picture cannot push the letter
			// out of the walk, and the declared image type is all it takes:
			// the browser is the decoder, and it draws nothing it cannot.
			if !strings.EqualFold(disposition, "attachment") &&
				strings.HasPrefix(strings.ToLower(strings.SplitN(partType, ";", 2)[0]), "image/") {
				if out.addPicture(partHeader.Get("Content-Id"), partType, decoded) {
					continue
				}
			}
			out.bytes += len(decoded)
			if isAttachment {
				if len(out.attachments) < MaxAttachments {
					out.attachments = append(out.attachments, Attachment{
						Name: cutRunes(name, 160), Size: size,
						MIME: strings.TrimSpace(strings.SplitN(partType, ";", 2)[0]),
					})
				}
				continue
			}
			if strings.HasPrefix(strings.ToLower(strings.SplitN(partType, ";", 2)[0]), "multipart/") {
				walk(partType, partEncoding, decoded, depth+1, out)
				continue
			}
			if strings.HasPrefix(strings.ToLower(strings.SplitN(partType, ";", 2)[0]), "text/") {
				text, _ := toUTF8(decoded, charsetOf(partType))
				switch {
				case strings.HasPrefix(strings.ToLower(partType), "text/html"):
					converted, links := htmlToText([]string{text})
					out.html = append(out.html, converted)
					out.htmlSources = append(out.htmlSources, text)
					out.addLinks(links)
				default:
					out.plain = append(out.plain, text)
				}
			}
			continue
		}
		return
	}
	if !strings.HasPrefix(mediaType, "text/") && mediaType != "" {
		return
	}
	decoded, _ := decodeTransfer(body, transferEncoding)
	out.bytes += len(decoded)
	text, _ := toUTF8(decoded, charsetOf(contentType))
	if mediaType == "text/html" || strings.Contains(strings.ToLower(contentType), "text/html") {
		converted, links := htmlToText([]string{text})
		out.html = append(out.html, converted)
		out.htmlSources = append(out.htmlSources, text)
		out.addLinks(links)
	} else {
		out.plain = append(out.plain, text)
	}
}

func charsetOf(contentType string) string {
	_, params, err := mime.ParseMediaType(strings.TrimSpace(contentType))
	if err != nil {
		return ""
	}
	return params["charset"]
}

// splitPart separates a part's header block from its body. A part whose
// headers did not arrive intact is skipped rather than guessed at.
func splitPart(part []byte) (textproto.MIMEHeader, []byte) {
	index := bytes.Index(part, []byte("\r\n\r\n"))
	width := 4
	if index < 0 {
		index = bytes.Index(part, []byte("\n\n"))
		width = 2
	}
	if index < 0 {
		return nil, nil
	}
	reader := textproto.NewReader(bufio.NewReader(bytes.NewReader(part[:index])))
	header, err := reader.ReadMIMEHeader()
	if err != nil && len(header) == 0 {
		return nil, nil
	}
	return header, part[index+width:]
}

// splitMultipart finds the parts between a multipart boundary's delimiter
// lines. It works on a truncated body: the last part simply ends early.
func splitMultipart(body []byte, boundary string) [][]byte {
	delimiter := []byte("--" + boundary)
	var parts [][]byte
	index := 0
	for {
		start := findDelimiter(body, index, delimiter)
		if start < 0 {
			break
		}
		lineEnd := bytes.IndexByte(body[start:], '\n')
		if lineEnd < 0 {
			break
		}
		lineEnd += start
		line := body[start:lineEnd]
		if bytes.HasPrefix(line, append(append([]byte{}, delimiter...), '-', '-')) {
			break
		}
		contentStart := lineEnd + 1
		next := findDelimiter(body, contentStart, delimiter)
		if next < 0 {
			parts = append(parts, trimTrailingNewline(body[contentStart:]))
			break
		}
		parts = append(parts, trimTrailingNewline(body[contentStart:next]))
		index = next
	}
	return parts
}

func findDelimiter(body []byte, from int, delimiter []byte) int {
	for {
		offset := bytes.Index(body[from:], delimiter)
		if offset < 0 {
			return -1
		}
		at := from + offset
		if at == 0 || body[at-1] == '\n' {
			return at
		}
		from = at + len(delimiter)
	}
}

func trimTrailingNewline(part []byte) []byte {
	part = bytes.TrimSuffix(part, []byte("\n"))
	part = bytes.TrimSuffix(part, []byte("\r"))
	return part
}

// decodeTransfer undoes one part's Content-Transfer-Encoding. A truncated
// transfer stream keeps whatever decoded cleanly, and size is the decoded
// length or, for a partial stream, the best estimate from the encoded bytes.
func decodeTransfer(body []byte, transferEncoding string) ([]byte, int) {
	switch strings.ToLower(strings.TrimSpace(transferEncoding)) {
	case "base64":
		compact := make([]byte, 0, len(body))
		for _, b := range body {
			if b != '\r' && b != '\n' && b != ' ' && b != '\t' {
				compact = append(compact, b)
			}
		}
		usable := len(compact) - len(compact)%4
		decoded, err := base64.StdEncoding.DecodeString(string(compact[:usable]))
		if err != nil {
			decoded, _ = base64.RawStdEncoding.DecodeString(strings.TrimRight(
				string(compact[:usable]), "="))
		}
		return decoded, len(compact) * 3 / 4
	case "quoted-printable":
		decoded, _ := io.ReadAll(quotedprintable.NewReader(bytes.NewReader(body)))
		return decoded, len(decoded)
	default:
		return body, len(body)
	}
}

// toUTF8 converts one text part. A label the decoder does not know falls back
// to UTF-8 when the bytes already are, and to GB18030 otherwise: a Chinese
// mailbox is the reason this reader exists, and its older mail often omitted
// the charset.
func toUTF8(data []byte, charset string) (string, error) {
	charset = strings.TrimSpace(strings.ToLower(charset))
	if charset == "" || charset == "us-ascii" || charset == "ascii" {
		if utf8.Valid(data) {
			return string(data), nil
		}
		charset = "gb18030"
	}
	if charset == "utf-8" || charset == "utf8" {
		return string(bytes.ToValidUTF8(data, []byte("�"))), nil
	}
	decoder, err := htmlindex.Get(charset)
	if err != nil || decoder == nil {
		decoder = simplifiedchinese.GB18030
	}
	decoded, err := decoder.NewDecoder().Bytes(data)
	if err != nil {
		return string(bytes.ToValidUTF8(data, []byte("�"))), nil
	}
	return string(decoded), nil
}

// decodeText undoes RFC 2047 encoded words in a header value.
func decodeText(value string) string {
	if value == "" {
		return ""
	}
	decoder := &mime.WordDecoder{CharsetReader: charsetReader}
	decoded, err := decoder.DecodeHeader(value)
	if err != nil {
		return strings.TrimSpace(value)
	}
	return strings.TrimSpace(decoded)
}

func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	decoder, err := htmlindex.Get(strings.ToLower(charset))
	if err != nil {
		decoder = simplifiedchinese.GB18030
	}
	return decoder.NewDecoder().Reader(input), nil
}

func parseAddresses(value string) []Address {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	decoded := decodeText(value)
	parsed, err := mail.ParseAddressList(decoded)
	if err != nil {
		if one, oneErr := mail.ParseAddress(decoded); oneErr == nil {
			parsed = []*mail.Address{one}
		} else {
			return []Address{{Address: cutRunes(decoded, 254)}}
		}
	}
	addresses := make([]Address, 0, len(parsed))
	for _, item := range parsed {
		if item == nil || item.Address == "" {
			continue
		}
		addresses = append(addresses, Address{Name: item.Name, Address: item.Address})
	}
	return addresses
}

// --- text shaping ---------------------------------------------------------

var blockTags = map[string]bool{
	"p": true, "div": true, "br": true, "tr": true, "li": true, "ul": true,
	"ol": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true,
	"h6": true, "blockquote": true, "table": true, "section": true,
	"article": true, "header": true, "footer": true, "hr": true, "pre": true,
	"dl": true, "dt": true, "dd": true, "td": true, "th": true,
}

// htmlToText is a small, forgiving reader for HTML mail: block tags become
// line breaks, anchors keep their words and contribute their address, and
// everything else is dropped. It never interprets HTML as anything but text,
// which is what makes it safe to hand the result to the page.
func htmlToText(sources []string) (string, []Link) {
	var out strings.Builder
	var links []Link
	seen := map[string]bool{}
	for _, source := range sources {
		text, found := htmlSourceToText(source)
		out.WriteString(text)
		out.WriteString("\n")
		for _, link := range found {
			if seen[link.URL] {
				continue
			}
			seen[link.URL] = true
			links = append(links, link)
		}
	}
	return out.String(), links
}

func htmlSourceToText(source string) (string, []Link) {
	var out strings.Builder
	var links []Link
	seen := map[string]bool{}
	lower := strings.ToLower(source)
	for index := 0; index < len(source); {
		if strings.HasPrefix(lower[index:], "<!--") {
			if end := strings.Index(lower[index+4:], "-->"); end >= 0 {
				index += 4 + end + 3
			} else {
				break
			}
			continue
		}
		if strings.HasPrefix(lower[index:], "<script") || strings.HasPrefix(lower[index:], "<style") {
			name := "script"
			if strings.HasPrefix(lower[index:], "<style") {
				name = "style"
			}
			if end := strings.Index(lower[index:], "</"+name); end >= 0 {
				index += end
			} else {
				break
			}
			continue
		}
		if strings.HasPrefix(lower[index:], "<a ") || strings.HasPrefix(lower[index:], "<a>") {
			end := strings.IndexByte(source[index:], '>')
			if end < 0 {
				break
			}
			tag := source[index : index+end+1]
			href := attribute(tag, "href")
			index += end + 1
			closeAt := strings.Index(lower[index:], "</a>")
			var inner string
			if closeAt >= 0 {
				inner = source[index : index+closeAt]
				index += closeAt + 4
			} else {
				inner = ""
			}
			label := strings.TrimSpace(html.UnescapeString(stripTags(inner)))
			if label != "" {
				out.WriteString(label)
			}
			if href != "" && (strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://")) &&
				!seen[href] && len(links) < MaxLinks {
				seen[href] = true
				links = append(links, Link{Text: cutRunes(label, 80), URL: cutRunes(href, 1000)})
			}
			continue
		}
		if strings.HasPrefix(lower[index:], "<img") {
			end := strings.IndexByte(source[index:], '>')
			if end < 0 {
				break
			}
			if alt := attribute(source[index:index+end+1], "alt"); alt != "" {
				out.WriteString(html.UnescapeString(alt))
			}
			index += end + 1
			continue
		}
		if strings.HasPrefix(lower[index:], "<") {
			end := strings.IndexByte(source[index:], '>')
			if end < 0 {
				break
			}
			tag := source[index : index+end+1]
			name := tagName(tag)
			if blockTags[name] {
				if name == "li" {
					out.WriteString("\n• ")
				} else {
					out.WriteString("\n")
				}
			}
			index += end + 1
			continue
		}
		next := strings.IndexByte(source[index:], '<')
		if next < 0 {
			out.WriteString(html.UnescapeString(source[index:]))
			break
		}
		out.WriteString(html.UnescapeString(source[index : index+next]))
		index += next
	}
	return out.String(), links
}

func stripTags(source string) string {
	var out strings.Builder
	for index := 0; index < len(source); {
		if source[index] == '<' {
			end := strings.IndexByte(source[index:], '>')
			if end < 0 {
				break
			}
			index += end + 1
			continue
		}
		next := strings.IndexByte(source[index:], '<')
		if next < 0 {
			out.WriteString(source[index:])
			break
		}
		out.WriteString(source[index : index+next])
		index += next
	}
	return out.String()
}

func tagName(tag string) string {
	tag = strings.TrimPrefix(tag, "<")
	tag = strings.TrimPrefix(tag, "/")
	end := 0
	for end < len(tag) {
		c := tag[end]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			break
		}
		end++
	}
	return strings.ToLower(tag[:end])
}

func attribute(tag, name string) string {
	lower := strings.ToLower(tag)
	needle := name + "="
	for index := 0; index < len(lower); {
		at := strings.Index(lower[index:], needle)
		if at < 0 {
			return ""
		}
		at += index
		if at > 0 {
			previous := lower[at-1]
			if previous != ' ' && previous != '\t' && previous != '\n' && previous != '\r' {
				index = at + len(needle)
				continue
			}
		}
		valueStart := at + len(needle)
		if valueStart >= len(tag) {
			return ""
		}
		quote := tag[valueStart]
		if quote == '"' || quote == '\'' {
			end := strings.IndexByte(tag[valueStart+1:], quote)
			if end < 0 {
				return ""
			}
			return html.UnescapeString(tag[valueStart+1 : valueStart+1+end])
		}
		end := valueStart
		for end < len(tag) && tag[end] != ' ' && tag[end] != '>' && tag[end] != '\t' {
			end++
		}
		return html.UnescapeString(tag[valueStart:end])
	}
	return ""
}

// collapse trims each line, folds long runs of blank lines into one, and keeps
// at most one blank line between paragraphs.
func collapse(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.ReplaceAll(text, " ", " ")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		line = strings.TrimRight(line, " \t")
		if strings.TrimSpace(line) == "" {
			if !blank && len(out) > 0 {
				out = append(out, "")
			}
			blank = true
			continue
		}
		blank = false
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

func cutRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return strings.TrimSpace(string(runes[:limit])) + "…"
}

func cutBytes(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := value[:limit]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}
