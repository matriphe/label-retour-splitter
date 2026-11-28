package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSplitRotate(t *testing.T) {
	im := image.NewNRGBA(image.Rect(0, 0, 140, 100))
	im.Set(0, 0, color.NRGBA{R: 255, A: 255})
	im.Set(139, 99, color.NRGBA{B: 255, A: 255})
	halves, e := split(im)
	if e != nil {
		t.Fatal(e)
	}
	if halves[0].Bounds().Dx() != 70 || halves[1].Bounds().Dx() != 70 {
		t.Fatal("incorrect split")
	}
	r := rotate(halves[0], 90)
	if r.Bounds().Dx() != 100 || r.Bounds().Dy() != 70 || r.NRGBAAt(99, 0).R != 255 {
		t.Fatal("incorrect rotation")
	}
}
func TestScores(t *testing.T) {
	a := labelScore(normalize("DHL Retoure Leitcode / Routingcode"), 3)
	b := labelScore(normalize("Sendungsinformation für Ihre Unterlagen QR Code nicht lesbar"), 0)
	if a < 5 || a-b < 5 || b >= 0 {
		t.Fatalf("scores %d %d", a, b)
	}
	if labelScore("", 0) != 0 {
		t.Fatal("blank classified")
	}
}

func TestFilePrefix(t *testing.T) {
	if got := filePrefix(filepath.Join("dir", "My document!.jpg")); got != "My_document" {
		t.Fatalf("filePrefix() = %q, want %q", got, "My_document")
	}
	if got := filePrefix("....pdf"); got != "input" {
		t.Fatalf("filePrefix() for empty name = %q, want %q", got, "input")
	}
}

func TestMagicAndPDF(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wrong.jpg")
	f, e := os.Create(path)
	if e != nil {
		t.Fatal(e)
	}
	im := image.NewNRGBA(image.Rect(0, 0, 140, 100))
	if e = png.Encode(f, im); e != nil {
		t.Fatal(e)
	}
	f.Close()
	_, kind, e := load(path, dir)
	if e != nil || kind != "image/png" {
		t.Fatalf("%s %v", kind, e)
	}
	p := filepath.Join(dir, "a5.pdf")
	if e = writePDF(p, image.NewNRGBA(image.Rect(0, 0, 70, 100))); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(p)
	if e != nil || !strings.Contains(string(b), "/MediaBox [0 0 419.527559 595.275591]") {
		t.Fatal("wrong PDF size")
	}
}
