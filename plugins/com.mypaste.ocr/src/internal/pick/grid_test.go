package pick

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func pngOf(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, img); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

// checker builds a small image whose four quadrants are known colours.
func checker(width, height int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			var pixel color.NRGBA
			switch {
			case x < width/2 && y < height/2:
				pixel = color.NRGBA{R: 255, A: 255}
			case x >= width/2 && y < height/2:
				pixel = color.NRGBA{G: 255, A: 255}
			case x < width/2:
				pixel = color.NRGBA{B: 255, A: 255}
			default:
				pixel = color.NRGBA{R: 255, G: 255, A: 255}
			}
			img.SetNRGBA(x, y, pixel)
		}
	}
	return img
}

func TestSmallCaptureKeepsEverySourcePixel(t *testing.T) {
	data := pngOf(t, checker(20, 10))
	grid, err := New(7, data)
	if err != nil {
		t.Fatal(err)
	}
	if grid.Scale != 1 || grid.Width != 20 || grid.Height != 10 ||
		grid.SourceWidth != 20 || grid.SourceHeight != 10 {
		t.Fatalf("grid geometry = %#v", grid)
	}
	if !strings.HasPrefix(grid.Preview, "data:image/jpeg;base64,") {
		t.Fatalf("preview = %.40q", grid.Preview)
	}
	cases := []struct {
		x, y int
		want string
	}{
		{1, 1, "#FF0000"},
		{18, 1, "#00FF00"},
		{1, 8, "#0000FF"},
		{18, 8, "#FFFF00"},
	}
	for _, test := range cases {
		if got := grid.PixelAt(test.x, test.y).Hex(); got != test.want {
			t.Errorf("pixel (%d,%d) = %s, want %s", test.x, test.y, got, test.want)
		}
	}
}

func TestSampleClampsAndBuildsTheMagnifier(t *testing.T) {
	grid, err := New(1, pngOf(t, checker(20, 10)))
	if err != nil {
		t.Fatal(err)
	}
	sample := grid.Sample(-2, 5)
	if sample.X != 0 || sample.Y != 9 {
		t.Fatalf("clamped sample = (%d,%d)", sample.X, sample.Y)
	}
	if sample.Color.Hex() != "#0000FF" {
		t.Fatalf("clamped colour = %s", sample.Color.Hex())
	}
	if len(sample.Cells) != 11*11 || sample.Radius != 5 {
		t.Fatalf("magnifier = %d cells, radius %d", len(sample.Cells), sample.Radius)
	}
	center := sample.Cells[5*11+5]
	if center != sample.Color.Hex() {
		t.Fatalf("magnifier centre = %s, sample = %s", center, sample.Color.Hex())
	}

	middle := grid.Sample(0.5, 0.5)
	if middle.Color.Hex() != "#FFFF00" {
		t.Fatalf("middle sample = %s", middle.Color.Hex())
	}
}

func TestSampleReadsTheSourcePixelUnderThePointer(t *testing.T) {
	// A 3-pixel-wide image with distinct columns proves the sampling grid is
	// a nearest copy, not a blend.
	img := image.NewNRGBA(image.Rect(0, 0, 3, 1))
	img.SetNRGBA(0, 0, color.NRGBA{R: 10, A: 255})
	img.SetNRGBA(1, 0, color.NRGBA{G: 20, A: 255})
	img.SetNRGBA(2, 0, color.NRGBA{B: 30, A: 255})
	grid, err := New(1, pngOf(t, img))
	if err != nil {
		t.Fatal(err)
	}
	for index, want := range []string{"#0A0000", "#001400", "#00001E"} {
		got := grid.Sample((float64(index)+0.5)/3, 0.5).Color.Hex()
		if got != want {
			t.Fatalf("column %d = %s, want %s", index, got, want)
		}
	}
}

func TestLargeCaptureIsReducedByAWholeFactorAndStaysBounded(t *testing.T) {
	grid, err := New(3, pngOf(t, checker(4000, 3000)))
	if err != nil {
		t.Fatal(err)
	}
	if grid.Scale < 3 {
		t.Fatalf("scale = %d, want a whole-factor reduction", grid.Scale)
	}
	if grid.Width > 1100 || grid.Height > 1100 {
		t.Fatalf("grid = %dx%d", grid.Width, grid.Height)
	}
	if len(grid.Preview) > previewBase64Limit+len("data:image/jpeg;base64,") {
		t.Fatalf("preview = %d bytes", len(grid.Preview))
	}
	if grid.PixelAt(0, 0).Hex() != "#FF0000" {
		t.Fatalf("top-left = %s", grid.PixelAt(0, 0).Hex())
	}
}

func TestNewRefusesWhatItCannotDecode(t *testing.T) {
	if _, err := New(1, []byte("not an image")); err == nil {
		t.Fatal("accepted a non-image")
	}
}
