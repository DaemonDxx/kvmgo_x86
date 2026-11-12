package vnc

import (
	"bytes"
	_ "embed"
	"image"
	"image/draw"
	"image/jpeg"
	"strings"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

//go:embed fonts/Azbuka04.ttf
var azbukaFont []byte

const (
	textMargin  = 20
	textFontPx  = 20
	textLineGap = 2
)

var textFont = sync.OnceValue(func() font.Face {
	parsed, err := opentype.Parse(azbukaFont)
	if err != nil {
		return basicfont.Face7x13
	}
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{
		Size:    textFontPx,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	if err != nil {
		return basicfont.Face7x13
	}
	return face
})

// makeTextJPEG renders black-background white text and encodes it as JPEG. It
// mirrors the Python make_text_jpeg helper: 20 px font, (20, 20) origin.
func makeTextJPEG(width, height, quality int, text string) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, errInvalidFrameSize
	}
	if quality <= 0 {
		quality = 75
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	// RGBA's zero value is transparent black; force opaque black so the JPEG
	// has a consistent background.
	draw.Draw(img, img.Bounds(), image.Black, image.Point{}, draw.Src)

	face := textFont()
	metrics := face.Metrics()
	ascent := metrics.Ascent.Ceil()
	lineHeight := (metrics.Ascent + metrics.Descent).Ceil() + textLineGap

	y := textMargin + ascent
	for _, line := range strings.Split(text, "\n") {
		drawer := &font.Drawer{
			Dst:  img,
			Src:  image.White,
			Face: face,
			Dot:  fixed.P(textMargin, y),
		}
		drawer.DrawString(line)
		y += lineHeight
	}

	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
