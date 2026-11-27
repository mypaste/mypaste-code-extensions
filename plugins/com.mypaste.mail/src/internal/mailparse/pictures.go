package mailparse

// A letter may carry its own pictures: a logo in the signature, a chart, a
// photo inline in the HTML part. The reading page draws them without ever
// fetching anything — the host's page policy allows exactly one image source,
// a data: URI — so every picture here is turned into one from bytes this
// reader checked itself.
//
// The declared Content-Type is never trusted: the first bytes decide. Only the
// raster formats a browser decodes as a picture are accepted; SVG, HTML and
// everything else is refused, because a picture that can carry script or load
// another address is not a picture this reader draws. Pictures are also
// bounded in bytes, in pixels and in count, and they share the letter's answer
// budget with its text: a letter whose text fills the answer simply carries no
// pictures.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"strings"
)

const (
	// MaxPictures bounds how many inline pictures one letter contributes.
	MaxPictures = 8
	// MaxPictureBytes bounds one picture's decoded size.
	MaxPictureBytes = 128 << 10
	// MaxPictureTotal bounds the pictures one letter keeps while reading, so a
	// body full of large parts is not held in memory only to be dropped.
	MaxPictureTotal = 192 << 10
	// PictureBudget is how much of the answer's envelope pictures may use. The
	// host caps the answer line at the configured text ceiling plus framing
	// (320 KiB at the default), and the letter's text is part of the same
	// line, so the pictures take only what the text left over.
	PictureBudget = 288 << 10
	// maxPicturePixels keeps one huge frame from stalling the pane.
	maxPicturePixels = 40 << 20
)

// Picture is one inline part the page may draw. ID is the Content-ID its HTML
// part refers to; URI is the only image address the page ever receives.
type Picture struct {
	ID  string `json:"id"`
	URI string `json:"uri"`
}

// picture is one part kept while reading, before the budget decides.
type picture struct {
	id  string
	uri string
}

// addPicture keeps one part's bytes when they are a picture this reader is
// willing to draw. contentID is the part's Content-ID header, which is how the
// HTML part refers to it (src="cid:..."). It reports whether the part was kept,
// so a picture is never also listed as an attachment.
func (c *collector) addPicture(contentID string, data []byte) bool {
	if len(c.pictures) >= MaxPictures || len(data) > MaxPictureBytes {
		return false
	}
	if c.pictureBytes+len(data) > MaxPictureTotal {
		return false
	}
	id := normalizeContentID(contentID)
	if id == "" || c.pictureIDs[id] {
		return false
	}
	mime := sniffPicture(data)
	if mime == "" {
		return false
	}
	if c.pictureIDs == nil {
		c.pictureIDs = map[string]bool{}
	}
	c.pictureIDs[id] = true
	c.pictureBytes += len(data)
	c.pictures = append(c.pictures, picture{id: id, uri: dataURI(mime, data)})
	return true
}

// pictureTable names every Content-ID the HTML may refer to.
func (c *collector) pictureTable() map[string]string {
	if len(c.pictures) == 0 {
		return nil
	}
	table := make(map[string]string, len(c.pictures))
	for _, item := range c.pictures {
		table[item.id] = item.uri
	}
	return table
}

// attachPictures hands the letter as many pictures as its answer still has
// room for. The letter is encoded once without them to measure the text, and
// every picture that does not fit is left out — the page names it instead.
func (c *collector) attachPictures(body *Body) {
	if len(c.pictures) == 0 {
		return
	}
	measured, err := json.Marshal(*body)
	if err != nil {
		return
	}
	room := PictureBudget - len(measured)
	for _, item := range c.pictures {
		cost := len(item.uri) + len(item.id) + 32
		if cost > room {
			continue
		}
		body.Pictures = append(body.Pictures, Picture{ID: item.id, URI: item.uri})
		room -= cost
	}
}

// sniffPicture names the format from the bytes themselves. An empty answer
// means the part is not a picture this reader draws, whatever its declared
// type said.
func sniffPicture(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		if soundPicture(data, "png") {
			return "image/png"
		}
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		if soundPicture(data, "jpeg") {
			return "image/jpeg"
		}
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		if soundPicture(data, "gif") {
			return "image/gif"
		}
	case len(data) >= 12 && bytes.HasPrefix(data, []byte("RIFF")) && string(data[8:12]) == "WEBP":
		// The standard library has no WebP decoder, so the container magic is
		// the check here; the browser refuses a broken one on its own.
		return "image/webp"
	}
	return ""
}

// soundPicture confirms the header parses and the frame is a sane size.
func soundPicture(data []byte, format string) bool {
	config, name, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || name != format {
		return false
	}
	if config.Width <= 0 || config.Height <= 0 {
		return false
	}
	return config.Width*config.Height <= maxPicturePixels
}

// dataURI is the one image address the page may receive.
func dataURI(mime string, data []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// normalizeContentID reduces a Content-ID header or a cid: reference to the
// one form both sides compare: no angle brackets, no white space, folded to
// lower case the way mail clients match them.
func normalizeContentID(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "<")
	value = strings.TrimSuffix(value, ">")
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 200 {
		return ""
	}
	return strings.ToLower(value)
}

// cidOf reads the Content-ID out of an img src, or "" for every other kind of
// address — http:, https:, data: and anything else is never drawn.
func cidOf(src string) string {
	src = strings.TrimSpace(src)
	if len(src) < 4 || !strings.EqualFold(src[:4], "cid:") {
		return ""
	}
	return normalizeContentID(src[4:])
}
