// Package pick turns one captured PNG into the two views the page needs: a
// small JPEG preview to draw, and a nearest-neighbour grid whose pixels keep
// their exact source colours. Sampling answers from that grid, so a colour is
// never guessed from the JPEG.
package pick

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
)

const (
	// maxSourcePixels mirrors the host's image write bound.
	maxSourcePixels = 64 << 20
	// previewBase64Limit keeps one response comfortably below the host's
	// default 256 KiB page/runtime text ceiling.
	previewBase64Limit = 150 << 10
	// MagnifierRadius is five cells each way: an 11×11 tile.
	MagnifierRadius = 5
)

var previewSides = []int{1100, 900, 760, 640, 520}

// Grid is one capture reduced by a whole integer factor. Grid pixel (x, y) is
// exactly source pixel (x*Scale, y*Scale), so the colour under the pointer is
// the source colour, not a blend.
type Grid struct {
	EntryID      int64
	Width        int
	Height       int
	SourceWidth  int
	SourceHeight int
	Scale        int
	Image        *image.NRGBA
	Preview      string
}

// Sample is one pointer position's answer: the exact colour, its three
// notations, and the magnifier tile around it.
type Sample struct {
	X, Y   int
	Color  Color
	Cells  []string
	Radius int
}

// New decodes one PNG or JPEG capture and builds the smallest preview that
// fits the response budget. Grid pixels are nearest copies of source pixels.
func New(entryID int64, data []byte) (*Grid, error) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("截图不是可识别的图片")
	}
	if format != "png" && format != "jpeg" {
		return nil, errors.New("截图格式不受支持")
	}
	bounds := img.Bounds()
	sourceWidth, sourceHeight := bounds.Dx(), bounds.Dy()
	if sourceWidth <= 0 || sourceHeight <= 0 {
		return nil, errors.New("截图尺寸无效")
	}
	if sourceWidth*sourceHeight > maxSourcePixels {
		return nil, fmt.Errorf("截图过大（%d 万像素），无法取色", sourceWidth*sourceHeight/10000)
	}

	longSide := sourceWidth
	if sourceHeight > longSide {
		longSide = sourceHeight
	}
	for index, side := range previewSides {
		scale := int(math.Ceil(float64(longSide) / float64(side)))
		if scale < 1 {
			scale = 1
		}
		grid := buildGrid(entryID, img, bounds, scale)
		quality := 76
		switch index {
		case 2:
			quality = 68
		case 3:
			quality = 60
		case 4:
			quality = 52
		}
		preview, err := encodePreview(grid.Image, quality)
		if err != nil {
			return nil, err
		}
		grid.Preview = preview
		if len(preview) <= previewBase64Limit+len("data:image/jpeg;base64,") {
			return grid, nil
		}
	}
	return nil, errors.New("截图预览超过大小上限")
}

func buildGrid(
	entryID int64, img image.Image, bounds image.Rectangle, scale int,
) *Grid {
	width := (bounds.Dx() + scale - 1) / scale
	height := (bounds.Dy() + scale - 1) / scale
	canvas := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		sourceY := bounds.Min.Y + y*scale
		for x := 0; x < width; x++ {
			sourceX := bounds.Min.X + x*scale
			r, g, b, _ := img.At(sourceX, sourceY).RGBA()
			offset := y*canvas.Stride + x*4
			canvas.Pix[offset] = uint8(r >> 8)
			canvas.Pix[offset+1] = uint8(g >> 8)
			canvas.Pix[offset+2] = uint8(b >> 8)
			canvas.Pix[offset+3] = 0xff
		}
	}
	return &Grid{
		EntryID:      entryID,
		Width:        width,
		Height:       height,
		SourceWidth:  bounds.Dx(),
		SourceHeight: bounds.Dy(),
		Scale:        scale,
		Image:        canvas,
	}
}

func encodePreview(img *image.NRGBA, quality int) (string, error) {
	var buffer bytes.Buffer
	if err := jpeg.Encode(&buffer, img, &jpeg.Options{Quality: quality}); err != nil {
		return "", errors.New("无法编码截图预览")
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buffer.Bytes()), nil
}

// Sample reads the grid pixel under a normalized pointer position. Values
// outside 0–1 are clamped to the nearest edge.
func (g *Grid) Sample(normalizedX, normalizedY float64) Sample {
	x := int(normalizedX * float64(g.Width))
	y := int(normalizedY * float64(g.Height))
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x >= g.Width {
		x = g.Width - 1
	}
	if y >= g.Height {
		y = g.Height - 1
	}
	pixel := g.pixel(x, y)
	cells := make([]string, 0, (MagnifierRadius*2+1)*(MagnifierRadius*2+1))
	for row := -MagnifierRadius; row <= MagnifierRadius; row++ {
		for column := -MagnifierRadius; column <= MagnifierRadius; column++ {
			cells = append(cells, g.pixel(
				clamp(x+column, 0, g.Width-1),
				clamp(y+row, 0, g.Height-1),
			).Hex())
		}
	}
	return Sample{X: x, Y: y, Color: pixel, Cells: cells, Radius: MagnifierRadius}
}

// PixelAt returns one grid pixel's colour; it is also the test seam for the
// nearest-neighbour contract.
func (g *Grid) PixelAt(x, y int) Color {
	return g.pixel(clamp(x, 0, g.Width-1), clamp(y, 0, g.Height-1))
}

func (g *Grid) pixel(x, y int) Color {
	offset := y*g.Image.Stride + x*4
	return NewColor(g.Image.Pix[offset], g.Image.Pix[offset+1], g.Image.Pix[offset+2])
}

func clamp(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}
