package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const (
	imagePageWidth  = 595.276
	imagePageHeight = 841.89
	imagePageMargin = 24.0
)

// canConvertImageNatively reports whether the Go image package can turn this
// image into a PDF without LibreOffice.
func canConvertImageNatively(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	default:
		return false
	}
}

// imageToPDF writes one A4 page containing the image, fitted inside a small
// margin and centered. The source image is not modified.
func imageToPDF(input, output string) (int64, error) {
	b := newBuilder(8)
	imageRef, imageW, imageH, err := embedImageFile(b, input)
	if err != nil {
		return 0, err
	}
	if imageW <= 0 || imageH <= 0 {
		return 0, fmt.Errorf("image has no pixels")
	}
	maxW := imagePageWidth - 2*imagePageMargin
	maxH := imagePageHeight - 2*imagePageMargin
	scale := math.Min(maxW/float64(imageW), maxH/float64(imageH))
	if scale <= 0 || math.IsInf(scale, 0) || math.IsNaN(scale) {
		return 0, fmt.Errorf("invalid image dimensions")
	}
	drawW := float64(imageW) * scale
	drawH := float64(imageH) * scale
	drawX := (imagePageWidth - drawW) / 2
	drawY := (imagePageHeight - drawH) / 2

	content := imagePageContent(drawW, drawH, drawX, drawY)
	catalog := b.alloc()
	pages := b.alloc()
	page := b.alloc()
	contentRef := b.alloc()
	b.set(contentRef, Stream{Dict: Dict{}, Data: content})
	b.set(page, Dict{
		"Type":     Name("Page"),
		"Parent":   boxedRef(pages.Num, pages.Gen),
		"MediaBox": Array{boxedNumber(0), boxedNumber(0), Number(imagePageWidth), Number(imagePageHeight)},
		"Resources": Dict{
			"XObject": Dict{"Im0": imageRef},
		},
		"Contents": boxedRef(contentRef.Num, contentRef.Gen),
	})
	b.set(pages, Dict{
		"Type":  Name("Pages"),
		"Kids":  Array{boxedRef(page.Num, page.Gen)},
		"Count": boxedNumber(1),
	})
	b.set(catalog, Dict{
		"Type":  Name("Catalog"),
		"Pages": boxedRef(pages.Num, pages.Gen),
	})
	info := b.alloc()
	b.set(info, Dict{
		"Producer": String{Bytes: []byte("Pedeef")},
		"Creator":  String{Bytes: []byte("Pedeef")},
	})
	b.root = catalog
	b.info = info
	return b.writeTo(output)
}

func imagePageContent(w, h, x, y float64) []byte {
	var buf bytes.Buffer
	buf.Grow(96)
	buf.WriteString("q\n")
	buf.WriteString(numberText(w))
	buf.WriteString(" 0 0 ")
	buf.WriteString(numberText(h))
	buf.WriteByte(' ')
	buf.WriteString(numberText(x))
	buf.WriteByte(' ')
	buf.WriteString(numberText(y))
	buf.WriteString(" cm\n/Im0 Do\nQ\n")
	return buf.Bytes()
}

// embedImageFile adds one image XObject to b. JPEGs with normal orientation
// are embedded as their original DCT stream; other formats are decoded and
// embedded as Flate-compressed pixels.
func embedImageFile(b *builder, path string) (Ref, int, int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Ref{}, 0, 0, err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".jpg" || ext == ".jpeg" {
		orientation := jpegOrientation(data)
		if orientation == 1 {
			if ref, w, h, ok := embedJPEGStream(b, data); ok {
				return ref, w, h, nil
			}
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return Ref{}, 0, 0, fmt.Errorf("decode JPEG: %w", err)
		}
		if orientation != 1 {
			img = orientImage(img, orientation)
		}
		ref, err := embedImage(b, img)
		if err != nil {
			return Ref{}, 0, 0, err
		}
		bounds := img.Bounds()
		return ref, bounds.Dx(), bounds.Dy(), nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Ref{}, 0, 0, fmt.Errorf("decode image: %w", err)
	}
	ref, err := embedImage(b, img)
	if err != nil {
		return Ref{}, 0, 0, err
	}
	bounds := img.Bounds()
	return ref, bounds.Dx(), bounds.Dy(), nil
}

// embedJPEGStream embeds a JPEG without decoding it when its color model is
// one PDF's DCTDecode understands directly.
func embedJPEGStream(b *builder, data []byte) (Ref, int, int, bool) {
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Ref{}, 0, 0, false
	}
	colorSpace := Name("")
	switch cfg.ColorModel {
	case color.YCbCrModel:
		colorSpace = "DeviceRGB"
	case color.GrayModel:
		colorSpace = "DeviceGray"
	default:
		return Ref{}, 0, 0, false
	}
	ref := b.alloc()
	b.set(ref, Stream{Dict: Dict{
		"Type":             Name("XObject"),
		"Subtype":          Name("Image"),
		"Width":            Number(cfg.Width),
		"Height":           Number(cfg.Height),
		"ColorSpace":       colorSpace,
		"BitsPerComponent": Number(8),
		"Filter":           Name("DCTDecode"),
	}, Data: data})
	return ref, cfg.Width, cfg.Height, true
}

// jpegOrientation reads the EXIF orientation tag, or 1 when the image has no
// usable EXIF orientation.
func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return 1
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xff {
			i++
			continue
		}
		for i < len(data) && data[i] == 0xff {
			i++
		}
		if i >= len(data) {
			break
		}
		marker := data[i]
		i++
		if marker == 0xd8 || marker == 0xd9 || marker == 0x01 {
			continue
		}
		if marker == 0xda || i+2 > len(data) {
			break
		}
		segmentLen := int(data[i])<<8 | int(data[i+1])
		if segmentLen < 2 || i+segmentLen > len(data) {
			break
		}
		if marker == 0xe1 && segmentLen >= 8 && bytes.Equal(data[i+2:i+8], []byte("Exif\x00\x00")) {
			return exifOrientation(data[i+8 : i+segmentLen])
		}
		i += segmentLen
	}
	return 1
}

func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var order binaryOrder
	switch string(tiff[:2]) {
	case "II":
		order = binaryOrder{little: true}
	case "MM":
		order = binaryOrder{}
	default:
		return 1
	}
	if order.u16(tiff[2:4]) != 42 {
		return 1
	}
	ifd := int(order.u32(tiff[4:8]))
	if ifd < 8 || ifd+2 > len(tiff) {
		return 1
	}
	count := int(order.u16(tiff[ifd : ifd+2]))
	if count > (len(tiff)-ifd-2)/12 {
		return 1
	}
	pos := ifd + 2
	for i := 0; i < count; i++ {
		entry := tiff[pos : pos+12]
		if order.u16(entry[:2]) != 0x0112 {
			pos += 12
			continue
		}
		if order.u16(entry[2:4]) != 3 || order.u32(entry[4:8]) < 1 {
			return 1
		}
		value := int(order.u16(entry[8:10]))
		if value < 1 || value > 8 {
			return 1
		}
		return value
	}
	return 1
}

type binaryOrder struct{ little bool }

func (o binaryOrder) u16(b []byte) uint16 {
	if o.little {
		return uint16(b[0]) | uint16(b[1])<<8
	}
	return uint16(b[0])<<8 | uint16(b[1])
}

func (o binaryOrder) u32(b []byte) uint32 {
	if o.little {
		return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
	}
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// orientImage applies the EXIF orientation transform, returning img itself
// when no transform is needed.
func orientImage(img image.Image, orientation int) image.Image {
	if orientation <= 1 || orientation > 8 {
		return img
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return img
	}
	outW, outH := w, h
	if orientation >= 5 {
		outW, outH = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, outW, outH))
	for y := 0; y < outH; y++ {
		for x := 0; x < outW; x++ {
			var sx, sy int
			switch orientation {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8:
				sx, sy = w-1-y, x
			}
			src := img.At(bounds.Min.X+sx, bounds.Min.Y+sy)
			dst.Set(x, y, color.NRGBAModel.Convert(src))
		}
	}
	return dst
}
