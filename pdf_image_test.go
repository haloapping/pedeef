package main

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func testImage(width, height int, c color.NRGBA) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func writePNG(t testing.TB, path string, img image.Image) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeJPEG(t testing.TB, path string, img image.Image) {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestImageToPDF(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "red.png")
	writePNG(t, input, testImage(120, 60, color.NRGBA{R: 230, G: 20, B: 20, A: 255}))
	output := filepath.Join(dir, "image.pdf")
	if _, err := imageToPDF(input, output); err != nil {
		t.Fatal(err)
	}
	info, err := Inspect(output)
	if err != nil {
		t.Fatal(err)
	}
	if info.Pages != 1 {
		t.Errorf("image PDF has %d pages, want 1", info.Pages)
	}
	doc, err := Open(output)
	if err != nil {
		t.Fatal(err)
	}
	g, err := geometryOfPage(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if g.DisplayW != imagePageWidth || g.DisplayH != imagePageHeight {
		t.Errorf("image page size = %vx%v, want %vx%v", g.DisplayW, g.DisplayH, imagePageWidth, imagePageHeight)
	}
}

func TestJPEGToPDFUsesDCTDecode(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "photo.jpg")
	writeJPEG(t, input, testImage(80, 40, color.NRGBA{R: 20, G: 140, B: 40, A: 255}))
	output := filepath.Join(dir, "image.pdf")
	if _, err := imageToPDF(input, output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("/DCTDecode")) {
		t.Error("JPEG was not embedded directly with DCTDecode")
	}
}

func TestOrientImage(t *testing.T) {
	// A 3×2 image with distinct top and bottom rows.
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	for x := 0; x < 3; x++ {
		img.SetNRGBA(x, 0, color.NRGBA{R: 255, A: 255})
		img.SetNRGBA(x, 1, color.NRGBA{B: 255, A: 255})
	}
	rotated := orientImage(img, 6) // 90° clockwise
	bounds := rotated.Bounds()
	if bounds.Dx() != 2 || bounds.Dy() != 3 {
		t.Fatalf("rotated bounds = %v, want 2×3", bounds)
	}
	// The source top-left becomes the rotated top-right: red.
	if got := color.NRGBAModel.Convert(rotated.At(1, 0)).(color.NRGBA); got.R < 200 {
		t.Errorf("rotated top-right = %+v, want red", got)
	}
}

func TestImageToPDFRenders(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("pdftoppm is not installed")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "blue.jpg")
	writeJPEG(t, input, testImage(90, 45, color.NRGBA{R: 10, G: 30, B: 220, A: 255}))
	output := filepath.Join(dir, "image.pdf")
	if _, err := imageToPDF(input, output); err != nil {
		t.Fatal(err)
	}
	data, err := renderPDFPage(output, 0)
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	p := color.NRGBAModel.Convert(img.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2)).(color.NRGBA)
	if p.B < 150 {
		t.Errorf("rendered image center = %+v, want blue", p)
	}
}

func BenchmarkImageToPDF(b *testing.B) {
	dir := b.TempDir()
	input := filepath.Join(dir, "image.png")
	writePNG(b, input, testImage(300, 200, color.NRGBA{R: 30, G: 90, B: 180, A: 255}))
	output := filepath.Join(dir, "image.pdf")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := imageToPDF(input, output); err != nil {
			b.Fatal(err)
		}
	}
}

func TestJPEGOrientationExif(t *testing.T) {
	// Minimal big-endian TIFF with one IFD entry for orientation = 6.
	tiff := []byte{
		'M', 'M', 0, 42, 0, 0, 0, 8,
		0, 1,
		0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0,
		0, 0, 0, 0,
	}
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segmentLen := len(payload) + 2
	data := []byte{0xff, 0xd8, 0xff, 0xe1, byte(segmentLen >> 8), byte(segmentLen)}
	data = append(data, payload...)
	data = append(data, 0xff, 0xd9)
	if got := jpegOrientation(data); got != 6 {
		t.Errorf("jpegOrientation = %d, want 6", got)
	}
}
