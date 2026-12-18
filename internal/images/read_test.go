package images

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"testing"
)

func decodeReading(t *testing.T, r Reading) image.Image {
	t.Helper()
	var img image.Image
	var err error
	switch r.MediaType {
	case "image/jpeg":
		if Sniff(r.Data) != FormatJPEG {
			t.Fatal("not a JPEG")
		}
		img, err = jpeg.Decode(bytes.NewReader(r.Data))
	case "image/png":
		if Sniff(r.Data) != FormatPNG {
			t.Fatal("not a PNG")
		}
		img, err = png.Decode(bytes.NewReader(r.Data))
	default:
		t.Fatalf("media type %q", r.MediaType)
	}
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != r.Width || b.Dy() != r.Height {
		t.Fatalf("bounds %v, reported %dx%d", b, r.Width, r.Height)
	}
	return img
}

func TestPrepareReadingFormats(t *testing.T) {
	src := sample(300, 200)
	webp, err := os.ReadFile("testdata/small.webp")
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"png": encPNG(t, src), "jpeg": encJPEG(t, src), "gif": encGIF(t, src), "webp": webp} {
		t.Run(name, func(t *testing.T) {
			m, err := PrepareReading(context.Background(), b, ForModel)
			if err != nil {
				t.Fatal(err)
			}
			if m.MediaType != "image/jpeg" {
				t.Fatalf("model reading %s", m.MediaType)
			}
			decodeReading(t, m)
			o, err := PrepareReading(context.Background(), b, ForOCR)
			if err != nil {
				t.Fatal(err)
			}
			if o.MediaType != "image/png" {
				t.Fatalf("ocr reading %s", o.MediaType)
			}
			if _, grey := decodeReading(t, o).(*image.Gray); !grey {
				t.Fatal("ocr reading is not grey")
			}
		})
	}
	// A small picture is not scaled up.
	r, err := PrepareReading(context.Background(), encPNG(t, src), ForModel)
	if err != nil || r.Width != 300 || r.Height != 200 {
		t.Fatalf("%v %dx%d", err, r.Width, r.Height)
	}
}

func TestPrepareReadingDropsPayloadsAndMetadata(t *testing.T) {
	payload := []byte("<html><script>alert(1)</script></html>PK\x03\x04")
	// A location tag in an Exif segment, as a phone writes one.
	seg := []byte("Exif\x00\x00GPSLatitude 51.5N")
	app1 := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(seg)+2))
	j := exifJPEG(t, sample(64, 64), 1)
	photo := append(append(append([]byte{0xff, 0xd8}, app1...), seg...), j[2:]...)
	for name, b := range map[string][]byte{
		"png+html":  append(encPNG(t, sample(64, 64)), payload...),
		"gif+zip":   append(encGIF(t, sample(64, 64)), payload...),
		"jpeg+exif": append(photo, payload...),
	} {
		for _, purpose := range []ReadPurpose{ForModel, ForOCR} {
			r, err := PrepareReading(context.Background(), b, purpose)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			for _, bad := range []string{"script", "PK\x03\x04", "Exif", "GPSLatitude"} {
				if bytes.Contains(r.Data, []byte(bad)) {
					t.Fatalf("%s: %q survived", name, bad)
				}
			}
			decodeReading(t, r)
		}
	}
}

func TestPrepareReadingUpright(t *testing.T) {
	// A tall picture, red on top, stored sideways: EXIF orientation 6 turns it a quarter
	// clockwise, so the reading is wide with the red half on the right.
	src := image.NewNRGBA(image.Rect(0, 0, 40, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 40; x++ {
			c := color.NRGBA{0, 0, 255, 255}
			if y < 40 {
				c = color.NRGBA{255, 0, 0, 255}
			}
			src.Set(x, y, c)
		}
	}
	r, err := PrepareReading(context.Background(), exifJPEG(t, src, 6), ForModel)
	if err != nil {
		t.Fatal(err)
	}
	img := decodeReading(t, r)
	if r.Width != 80 || r.Height != 40 {
		t.Fatalf("%dx%d", r.Width, r.Height)
	}
	if red, _, blue, _ := img.At(75, 20).RGBA(); red < blue {
		t.Fatal("right side is not red")
	}
	if red, _, blue, _ := img.At(4, 20).RGBA(); blue < red {
		t.Fatal("left side is not blue")
	}
	if jpegOrientation(r.Data) != 1 {
		t.Fatal("orientation kept")
	}
}

func TestPrepareReadingTransparencyOnWhite(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 32, 32)) // fully transparent
	src.Set(16, 16, color.NRGBA{0, 0, 0, 255})
	r, err := PrepareReading(context.Background(), encPNG(t, src), ForOCR)
	if err != nil {
		t.Fatal(err)
	}
	if g := decodeReading(t, r).(*image.Gray).GrayAt(0, 0).Y; g != 255 {
		t.Fatalf("background %d, want white", g)
	}
}

func TestPrepareReadingSizeLimits(t *testing.T) {
	grey := func(w, h int) []byte {
		img := image.NewGray(image.Rect(0, 0, w, h))
		for i := range img.Pix {
			img.Pix[i] = 200
		}
		return encPNG(t, img)
	}
	r, err := PrepareReading(context.Background(), grey(3000, 2000), ForModel)
	if err != nil {
		t.Fatal(err)
	}
	if max(r.Width, r.Height) > 1568 || r.Width*r.Height > 1_150_000 || r.Width < r.Height {
		t.Fatalf("model reading %dx%d", r.Width, r.Height)
	}
	// A long screenshot keeps its shape for OCR, within 6 megapixels.
	r, err = PrepareReading(context.Background(), grey(1000, 9000), ForOCR)
	if err != nil {
		t.Fatal(err)
	}
	if r.Width*r.Height > 6_000_000 || r.Height > 8192 || r.Width < 700 {
		t.Fatalf("ocr reading %dx%d", r.Width, r.Height)
	}
}

func TestPrepareReadingRefuses(t *testing.T) {
	ctx := context.Background()
	full := encPNG(t, sample(64, 64))
	jpg := encJPEG(t, sample(64, 64))
	for name, b := range map[string][]byte{
		"svg":            []byte(`<svg xmlns="http://www.w3.org/2000/svg"><text>pay to 1234</text></svg>`),
		"pdf":            []byte("%PDF-1.7\n1 0 obj\n"),
		"text":           []byte("hello"),
		"empty":          nil,
		"truncated_png":  full[:len(full)/2],
		"truncated_jpeg": jpg[:len(jpg)/2],
	} {
		if _, err := PrepareReading(ctx, b, ForModel); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: got %v, want ErrUnsupported", name, err)
		}
	}
	if _, err := PrepareReading(ctx, encPNG(t, sample(8, 8)), ForOCR); !errors.Is(err, ErrDimensions) {
		t.Fatalf("tiny: %v", err)
	}
	// A header claiming 25 megapixels is refused before decoding.
	bomb := encPNG(t, sample(20, 20))
	binary.BigEndian.PutUint32(bomb[16:20], 5000)
	binary.BigEndian.PutUint32(bomb[20:24], 5000)
	if _, err := PrepareReading(ctx, bomb, ForModel); !errors.Is(err, ErrDimensions) && !errors.Is(err, ErrUnsupported) {
		t.Fatalf("bomb: %v", err)
	}
	big := make([]byte, MaxReadBytes+1)
	copy(big, full)
	if _, err := PrepareReading(ctx, big, ForModel); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("big: %v", err)
	}
	if _, err := PrepareReading(ctx, full, ReadPurpose(9)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unknown purpose: %v", err)
	}
}
