package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPageGeometryRotationMatrices(t *testing.T) {
	tests := []struct {
		rotate                                     int
		displayW, displayH                         float64
		bottomLeft, bottomRight, topLeft, topRight [2]float64
	}{
		{0, 100, 200, [2]float64{10, 20}, [2]float64{110, 20}, [2]float64{10, 220}, [2]float64{110, 220}},
		{90, 200, 100, [2]float64{110, 20}, [2]float64{110, 220}, [2]float64{10, 20}, [2]float64{10, 220}},
		{180, 100, 200, [2]float64{110, 220}, [2]float64{10, 220}, [2]float64{110, 20}, [2]float64{10, 20}},
		{270, 200, 100, [2]float64{10, 220}, [2]float64{10, 20}, [2]float64{110, 220}, [2]float64{110, 20}},
	}
	for _, tt := range tests {
		doc := &Document{pages: []Page{{Dict: Dict{
			"MediaBox": Array{Number(0), Number(0), Number(200), Number(200)},
			"CropBox":  Array{Number(10), Number(20), Number(110), Number(220)},
			"Rotate":   Number(tt.rotate),
		}}}}
		g, err := geometryOfPage(doc, 0)
		if err != nil {
			t.Fatalf("rotate %d: %v", tt.rotate, err)
		}
		if g.DisplayW != tt.displayW || g.DisplayH != tt.displayH {
			t.Errorf("rotate %d display = %vx%v, want %vx%v", tt.rotate, g.DisplayW, g.DisplayH, tt.displayW, tt.displayH)
		}
		m := g.displayToUser()
		point := func(x, y float64) [2]float64 {
			return [2]float64{m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]}
		}
		for name, got := range map[string][2]float64{
			"bottom-left":  point(0, 0),
			"bottom-right": point(g.DisplayW, 0),
			"top-left":     point(0, g.DisplayH),
			"top-right":    point(g.DisplayW, g.DisplayH),
		} {
			var want [2]float64
			switch name {
			case "bottom-left":
				want = tt.bottomLeft
			case "bottom-right":
				want = tt.bottomRight
			case "top-left":
				want = tt.topLeft
			case "top-right":
				want = tt.topRight
			}
			if got != want {
				t.Errorf("rotate %d %s = %v, want %v", tt.rotate, name, got, want)
			}
		}
	}
}

func TestWinAnsiEncoding(t *testing.T) {
	got, err := encodeWinAnsi("Hello, café — “quoted”")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(got, []byte("caf\xe9")) || !bytes.Contains(got, []byte{0x97}) {
		t.Errorf("encoded text = %q", got)
	}
	if _, err := encodeWinAnsi("emoji 😀"); err == nil {
		t.Error("emoji was accepted by the standard font encoder")
	}
}

func TestApplyEditsTextAndImage(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input.pdf")
	original := makeClassicPDF("Original page one", "Original page two")
	if err := os.WriteFile(input, original, 0o600); err != nil {
		t.Fatal(err)
	}
	signature := filepath.Join(dir, "signature.png")
	img := image.NewNRGBA(image.Rect(0, 0, 20, 10))
	for y := 0; y < 10; y++ {
		for x := 0; x < 20; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 20, G: 80, B: 220, A: 180})
		}
	}
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(signature, pngData.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "edited.pdf")
	res, err := ApplyEdits(input, output, []Overlay{
		{Page: 0, Kind: textOverlay, Text: "Approved\n2026", FontSize: 18, X: 0.2, Y: 0.2},
		{Page: 1, Kind: imageOverlay, ImagePath: signature, X: 0.4, Y: 0.5, W: 0.3, H: 0.15},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Pages != 2 || res.Edits != 2 || res.Bytes == 0 {
		t.Errorf("result = %+v", res)
	}
	info, err := Inspect(output)
	if err != nil {
		t.Fatal(err)
	}
	if info.Pages != 2 {
		t.Errorf("output has %d pages, want 2", info.Pages)
	}
	after, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, original) {
		t.Error("source PDF was modified")
	}
	doc, err := Open(output)
	if err != nil {
		t.Fatal(err)
	}
	g, err := geometryOfPage(doc, 0)
	if err != nil || g.DisplayW <= 0 || g.DisplayH <= 0 {
		t.Fatalf("output page geometry: %+v, %v", g, err)
	}
}

func TestApplyEditsRejectsUnsupportedText(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input.pdf")
	if err := os.WriteFile(input, makeClassicPDF("Page"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := ApplyEdits(input, filepath.Join(dir, "out.pdf"), []Overlay{
		{Page: 0, Kind: textOverlay, Text: "😀", FontSize: 12, X: 0.1, Y: 0.1},
	}, nil)
	if err == nil {
		t.Fatal("unsupported text was accepted")
	}
}

func TestRenderPDFPage(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		if _, err := findOfficeConverter(); err != nil {
			t.Skip("no PDF page renderer is installed")
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "page.pdf")
	if err := os.WriteFile(path, makeClassicPDF("Rendered page"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := renderPDFPage(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if format != "png" || cfg.Width <= 0 || cfg.Height <= 0 {
		t.Errorf("rendered image = %s %dx%d", format, cfg.Width, cfg.Height)
	}
}

func TestRenderPDFPageOffice(t *testing.T) {
	if _, err := findOfficeConverter(); err != nil {
		t.Skip("LibreOffice is not installed:", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "page.pdf")
	if err := os.WriteFile(path, makeClassicPDF("Office rendered page"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := renderPDFPageOffice(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || format != "png" || cfg.Width <= 0 {
		t.Fatalf("rendered image = %v %s %v", cfg, format, err)
	}
}

func TestApplyEditsRendersImageAtPosition(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("pdftoppm is not installed")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "blank.pdf")
	if err := os.WriteFile(input, makeClassicPDF(""), 0o600); err != nil {
		t.Fatal(err)
	}
	red := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			red.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
		}
	}
	imagePath := filepath.Join(dir, "red.png")
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, red); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(imagePath, encoded.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "edited.pdf")
	_, err := ApplyEdits(input, output, []Overlay{{
		Page: 0, Kind: imageOverlay, ImagePath: imagePath,
		X: 0.5, Y: 0.5, W: 0.2, H: 0.2,
	}}, nil)
	if err != nil {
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
	bounds := img.Bounds()
	at := func(fx, fy float64) color.NRGBA {
		r, g, b, a := img.At(bounds.Min.X+int(fx*float64(bounds.Dx())), bounds.Min.Y+int(fy*float64(bounds.Dy()))).RGBA()
		return color.NRGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)}
	}
	inside := at(0.6, 0.6)
	corner := at(0.05, 0.05)
	if inside.R < 200 || inside.G > 60 || inside.B > 60 {
		t.Errorf("center pixel = %+v, want the red overlay", inside)
	}
	if corner.R < 240 || corner.G < 240 || corner.B < 240 {
		t.Errorf("corner pixel = %+v, want white page background", corner)
	}
}

func TestRenderPDFPageSecondPage(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		if _, err := findOfficeConverter(); err != nil {
			t.Skip("no PDF page renderer is installed")
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "pages.pdf")
	if err := os.WriteFile(path, makeClassicPDF("First", "Second"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := renderPDFPage(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, format, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || format != "png" {
		t.Fatalf("second page render: %s %v", format, err)
	}
}

func TestApplyEditsObjectStreamPDF(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "modern.pdf")
	if err := os.WriteFile(input, makeObjectStreamPDF("Object stream page"), 0o600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "modern-edited.pdf")
	if _, err := ApplyEdits(input, output, []Overlay{{
		Page: 0, Kind: textOverlay, Text: "OVERLAY", FontSize: 16, X: 0.3, Y: 0.4,
	}}, nil); err != nil {
		t.Fatal(err)
	}
	info, err := Inspect(output)
	if err != nil {
		t.Fatal(err)
	}
	if info.Pages != 1 {
		t.Errorf("output pages = %d, want 1", info.Pages)
	}
}
