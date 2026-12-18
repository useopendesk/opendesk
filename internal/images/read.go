package images

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"

	"golang.org/x/image/draw"
)

// Pictures a person sent, prepared to be read for what they show or say: by a model that
// sees pictures, or by the OCR program (contracts/agent.md "Pictures"). PrepareReading
// decodes PNG, JPEG, GIF (first frame) and WebP itself, turns the picture upright, scales
// it down and encodes a new image, so no reader ever gets the file as it arrived: trailing
// payloads, metadata (a photo's location, its camera) and other formats stay behind.

// Limits on a picture read for its content.
const (
	MaxReadBytes  = 20 << 20
	MaxReadPixels = 16_000_000
	maxReadSide   = 16384
)

// ReadPurpose says who reads a prepared picture.
type ReadPurpose int

const (
	// ForModel is a model that sees pictures: at most 1568 px a side and 1.15 megapixels,
	// the size vision models read at, as JPEG.
	ForModel ReadPurpose = iota
	// ForOCR is the OCR program: at most 8192 px a side and 6 megapixels, so a long
	// screenshot keeps legible text, as a grey PNG.
	ForOCR
)

type readLimit struct{ side, pixels int }

var readLimits = map[ReadPurpose]readLimit{
	ForModel: {1568, 1_150_000},
	ForOCR:   {8192, 6_000_000},
}

// Reading is a picture prepared to be read.
type Reading struct {
	Data      []byte
	MediaType string // image/jpeg or image/png
	Width     int
	Height    int
}

// readSlots bounds the pictures decoded at once: a full-size picture takes tens of MB.
var readSlots = make(chan struct{}, 2)

// PrepareReading checks and decodes a picture and renders it for purpose: ErrTooLarge over
// MaxReadBytes, ErrDimensions under MinSide a side or over MaxReadPixels, ErrUnsupported
// for anything that is not a whole PNG, JPEG, GIF or WebP image (SVG, PDF, truncated files).
func PrepareReading(ctx context.Context, b []byte, purpose ReadPurpose) (Reading, error) {
	lim, ok := readLimits[purpose]
	if !ok {
		return Reading{}, ErrUnsupported
	}
	if len(b) > MaxReadBytes {
		return Reading{}, ErrTooLarge
	}
	f := Sniff(b)
	if f == "" {
		return Reading{}, ErrUnsupported
	}
	cfg, err := decodeConfig(f, bytes.NewReader(b))
	if err != nil {
		return Reading{}, ErrUnsupported
	}
	if cfg.Width < MinSide || cfg.Height < MinSide || cfg.Width > maxReadSide || cfg.Height > maxReadSide ||
		cfg.Width*cfg.Height > MaxReadPixels {
		return Reading{}, ErrDimensions
	}
	select {
	case readSlots <- struct{}{}:
	case <-ctx.Done():
		return Reading{}, ctx.Err()
	}
	defer func() { <-readSlots }()
	img, err := decode(f, bytes.NewReader(b))
	if err != nil {
		return Reading{}, ErrUnsupported
	}
	if r := img.Bounds(); r.Dx() != cfg.Width || r.Dy() != cfg.Height {
		return Reading{}, ErrUnsupported
	}
	img = fitWithin(img, lim.side, lim.pixels)
	if f == FormatJPEG {
		if o := jpegOrientation(b); o > 1 {
			img = orient(img, o)
		}
	}
	flat := onWhite(img)
	r := flat.Bounds()
	out := Reading{Width: r.Dx(), Height: r.Dy()}
	var buf bytes.Buffer
	if purpose == ForOCR {
		grey := image.NewGray(r)
		draw.Draw(grey, r, flat, r.Min, draw.Src)
		out.MediaType = "image/png"
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		err = enc.Encode(&buf, grey)
	} else {
		out.MediaType = "image/jpeg"
		err = jpeg.Encode(&buf, flat, &jpeg.Options{Quality: 88})
	}
	if err != nil {
		return Reading{}, err
	}
	out.Data = buf.Bytes()
	return out, nil
}

// fitWithin scales img down (never up) to at most side pixels a side and pixels in all.
func fitWithin(img image.Image, side, pixels int) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	s := 1.0
	if m := max(w, h); m > side {
		s = float64(side) / float64(m)
	}
	if p := float64(w) * float64(h) * s * s; p > float64(pixels) {
		s *= math.Sqrt(float64(pixels) / p)
	}
	if s >= 1 {
		return img
	}
	tw, th := max(1, int(float64(w)*s)), max(1, int(float64(h)*s))
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	draw.BiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// onWhite lays img on a white canvas at the origin: dark text on a transparent screenshot
// stays readable, and JPEG has no transparency.
func onWhite(img image.Image) *image.RGBA {
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}
