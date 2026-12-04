package mailparse

// A letter may carry its own pictures: a logo in the signature, a chart, a
// photo inline in the HTML part. The reading page draws them from the bytes the
// letter carried, encoded as a data: URI — an address the page can draw without
// fetching anything. The part's declared Content-Type names the format; the
// browser is the only decoder in the path, and it shows nothing for bytes it
// cannot draw.
//
// Pictures share the letter's answer budget with its text. The host refuses an
// answer line that outgrows the configured ceiling, so a picture that does not
// fit is left out rather than risking the whole letter; the page names it by
// its alt text instead.

import (
	"encoding/base64"
	"encoding/json"
	"mime"
	"strings"
)

const (
	// PictureBudget is how much of the answer's envelope pictures may use. The
	// host caps the answer line at the configured text ceiling plus framing
	// (320 KiB at the default), and the letter's text is part of the same
	// line, so the pictures take only what the text left over.
	PictureBudget = 288 << 10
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

// addPicture keeps one inline part as a picture. declaredType is the part's own
// Content-Type; contentID is its Content-ID header, which is how the HTML part
// refers to it (src="cid:..."). It reports whether the part was kept, so a
// picture is never also listed as an attachment.
func (c *collector) addPicture(contentID, declaredType string, data []byte) bool {
	pictureType := pictureMediaType(declaredType)
	if pictureType == "" || len(data) == 0 {
		return false
	}
	id := normalizeContentID(contentID)
	if id == "" || c.pictureIDs[id] {
		return false
	}
	if c.pictureIDs == nil {
		c.pictureIDs = map[string]bool{}
	}
	c.pictureIDs[id] = true
	c.pictures = append(c.pictures, picture{id: id, uri: dataURI(pictureType, data)})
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

// pictureList names every inline part the letter carried, without the answer
// budget applied: the document builder decides which of them fit inside the
// document it is writing.
func (c *collector) pictureList() []Picture {
	list := make([]Picture, 0, len(c.pictures))
	for _, item := range c.pictures {
		list = append(list, Picture{ID: item.id, URI: item.uri})
	}
	return list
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

// pictureMediaType reduces a declared image type to the one form a data: URI
// carries: the media type alone, lower case. An empty answer means the part is
// not declared as an image.
func pictureMediaType(declared string) string {
	declared = strings.TrimSpace(declared)
	mediaType := declared
	if parsed, _, err := mime.ParseMediaType(declared); err == nil {
		mediaType = parsed
	} else if at := strings.IndexByte(mediaType, ';'); at >= 0 {
		mediaType = mediaType[:at]
	}
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	subtype := strings.TrimPrefix(mediaType, "image/")
	if subtype == "" || subtype == mediaType {
		return ""
	}
	for _, character := range subtype {
		switch {
		case character >= 'a' && character <= 'z',
			character >= '0' && character <= '9',
			character == '.', character == '+', character == '-':
		default:
			return ""
		}
	}
	return "image/" + subtype
}

// dataURI is the one image address the page may receive for a carried part.
func dataURI(pictureType string, data []byte) string {
	return "data:" + pictureType + ";base64," + base64.StdEncoding.EncodeToString(data)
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
// address.
func cidOf(src string) string {
	src = strings.TrimSpace(src)
	if len(src) < 4 || !strings.EqualFold(src[:4], "cid:") {
		return ""
	}
	return normalizeContentID(src[4:])
}
