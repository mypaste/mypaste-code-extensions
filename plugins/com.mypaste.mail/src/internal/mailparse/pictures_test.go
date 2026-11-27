package mailparse

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

// tinyPNG is a real 2×2 PNG, so every check here runs against bytes a browser
// would actually decode.
func tinyPNG(t *testing.T) []byte {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, 2, 2))
	canvas.Set(0, 0, color.RGBA{R: 0xa9, G: 0x50, B: 0x2f, A: 0xff})
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, canvas); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buffer.Bytes()
}

func letterWithPicture(t *testing.T, picture string, contentType string, html string) []byte {
	t.Helper()
	return []byte("--b\r\n" +
		"Content-Type: text/html; charset=utf-8\r\n\r\n" +
		html + "\r\n" +
		"--b\r\n" +
		"Content-Type: " + contentType + "\r\n" +
		"Content-Transfer-Encoding: base64\r\n" +
		"Content-ID: <logo@example>\r\n" +
		"Content-Disposition: inline\r\n\r\n" +
		picture + "\r\n" +
		"--b--\r\n")
}

func TestAnInlinePictureIsDrawnFromItsOwnBytes(t *testing.T) {
	encoded := base64.StdEncoding.EncodeToString(tinyPNG(t))
	extracted := Extract("multipart/related; boundary=b", "",
		letterWithPicture(t, encoded, "image/png",
			`<p>Look:</p><p><img src="cid:logo@example" alt="Our logo"></p>`))

	if len(extracted.Pictures) != 1 {
		t.Fatalf("pictures = %+v", extracted.Pictures)
	}
	if extracted.Pictures[0].ID != "logo@example" {
		t.Errorf("id = %q", extracted.Pictures[0].ID)
	}
	if !strings.HasPrefix(extracted.Pictures[0].URI, "data:image/png;base64,") {
		t.Errorf("uri = %.40q", extracted.Pictures[0].URI)
	}
	var imageBlock *Block
	for index := range extracted.Blocks {
		if extracted.Blocks[index].Kind == "image" {
			imageBlock = &extracted.Blocks[index]
		}
	}
	if imageBlock == nil {
		t.Fatalf("blocks = %+v", extracted.Blocks)
	}
	if imageBlock.Picture != "logo@example" || imageBlock.Text != "Our logo" {
		t.Errorf("image block = %+v", imageBlock)
	}
	if len(extracted.Attachments) != 0 {
		t.Errorf("an inline picture became an attachment: %+v", extracted.Attachments)
	}
}

func TestTheDeclaredPictureTypeNamesTheDataURI(t *testing.T) {
	// The part's own type is what the data: URI carries; the reader does not
	// decode the bytes to guess a format, so a format the browser knows and Go
	// does not — WebP, AVIF, SVG — travels as the type the letter declared.
	for _, declared := range []string{"image/webp", "image/avif", "IMAGE/JPEG; name=x.jpg"} {
		collector := &collector{}
		if !collector.addPicture("<logo@example>", declared, []byte("bytes")) {
			t.Fatalf("declared %q was refused", declared)
		}
		uri := collector.pictureTable()["logo@example"]
		wanted := "data:" + strings.ToLower(strings.SplitN(declared, ";", 2)[0]) + ";base64,"
		if !strings.HasPrefix(uri, wanted) {
			t.Errorf("declared %q gave %.30q", declared, uri)
		}
	}
}

func TestAPartThatIsNotDeclaredAnImageIsNotAPicture(t *testing.T) {
	collector := &collector{}
	if collector.addPicture("<logo@example>", "text/html", []byte("<svg/>")) {
		t.Fatal("kept a part that was not declared an image")
	}
	if collector.addPicture("<logo@example>", "", []byte("bytes")) {
		t.Fatal("kept a part with no declared type")
	}
	if collector.addPicture("<logo@example>", "image/", []byte("bytes")) {
		t.Fatal("kept a part with an empty subtype")
	}
	if collector.addPicture("", "image/png", []byte("bytes")) {
		t.Fatal("kept a picture with no Content-ID to refer to it")
	}
}

func TestARemotePictureIsDrawnFromItsAddress(t *testing.T) {
	extracted := Extract("text/html; charset=utf-8", "",
		[]byte(`<p>Hi</p><p><img src="https://tracker.example/p.gif" alt="Pixel"></p>`))
	if len(extracted.Pictures) != 0 {
		t.Fatalf("a remote picture needs no inline bytes: %+v", extracted.Pictures)
	}
	var imageBlock *Block
	for index := range extracted.Blocks {
		if extracted.Blocks[index].Kind == "image" {
			imageBlock = &extracted.Blocks[index]
		}
	}
	if imageBlock == nil {
		t.Fatalf("remote image drew no block: %+v", extracted.Blocks)
	}
	if imageBlock.Source != "https://tracker.example/p.gif" || imageBlock.Text != "Pixel" {
		t.Errorf("image block = %+v", imageBlock)
	}
}

func TestOnlyHttpAddressesBecomeAnImage(t *testing.T) {
	for _, address := range []string{"javascript:alert(1)", "data:image/png;base64,AA", "file:///etc/passwd", "cid:nothing"} {
		extracted := Extract("text/html; charset=utf-8", "",
			[]byte(`<img src="`+address+`" alt="x">`))
		for _, block := range extracted.Blocks {
			if block.Kind == "image" {
				t.Fatalf("%q drew a block: %+v", address, block)
			}
		}
	}
}

func TestPicturesYieldToTheLettersText(t *testing.T) {
	picture := base64.StdEncoding.EncodeToString(tinyPNG(t))
	extracted := Extract("multipart/related; boundary=b", "",
		letterWithPicture(t, picture, "image/png",
			`<p><img src="cid:logo@example" alt="logo"></p>`))
	if len(extracted.Pictures) != 1 {
		t.Fatalf("a small picture should fit: %+v", extracted.Pictures)
	}
	// The same letter with the budget already spent by text keeps the text
	// and drops the picture, rather than producing an answer the host refuses.
	collector := &collector{}
	collector.addPicture("<logo@example>", "image/png", tinyPNG(t))
	body := Body{Text: strings.Repeat("字", PictureBudget/3)}
	collector.attachPictures(&body)
	if len(body.Pictures) != 0 {
		t.Fatalf("pictures = %+v", body.Pictures)
	}
	if body.Text == "" {
		t.Fatal("text was lost")
	}
}
