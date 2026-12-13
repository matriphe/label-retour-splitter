package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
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

func TestSplitRejectsNonA4AspectRatio(t *testing.T) {
	_, err := split(image.NewNRGBA(image.Rect(0, 0, 100, 100)))
	if err == nil {
		t.Fatal("expected square input to be rejected")
	}
}

func TestRotateAllQuarterTurns(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 3))
	src.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	for _, angle := range []int{90, 180, 270} {
		got := rotate(src, angle)
		wantW, wantH := 2, 3
		wantX, wantY := 1, 2
		if angle == 90 {
			wantW, wantH, wantX, wantY = 3, 2, 2, 0
		} else if angle == 270 {
			wantW, wantH, wantX, wantY = 3, 2, 0, 1
		}
		if got.Bounds().Dx() != wantW || got.Bounds().Dy() != wantH {
			t.Fatalf("rotation %d has bounds %v", angle, got.Bounds())
		}
		if got.NRGBAAt(wantX, wantY).R != 255 {
			t.Fatalf("rotation %d moved the marked pixel incorrectly", angle)
		}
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

func TestOrientationKeywords(t *testing.T) {
	if got := orientationKeywords("leitcode sendungsinformation"); got != 20 {
		t.Fatalf("orientationKeywords() = %d, want 20", got)
	}
	if got := orientationKeywords("ordinary text"); got != 0 {
		t.Fatalf("orientationKeywords() = %d, want 0", got)
	}
}

func TestBarcodeBands(t *testing.T) {
	im := image.NewNRGBA(image.Rect(0, 0, 120, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 120; x++ {
			im.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	for y := 20; y < 50; y++ {
		for x := 10; x < 110; x += 2 {
			im.SetNRGBA(x, y, color.NRGBA{A: 255})
		}
	}
	if got := barcodeBands(im); got < 1 {
		t.Fatalf("barcodeBands() = %d, want at least 1", got)
	}
	if got := barcodeBands(image.NewNRGBA(image.Rect(0, 0, 80, 80))); got != 0 {
		t.Fatalf("barcodeBands() on small image = %d, want 0", got)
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

func TestFormatVersion(t *testing.T) {
	tests := []struct {
		name, version, revision, want string
	}{
		{name: "release", version: "0.1.0", revision: "abcdef123456", want: "0.1.0"},
		{name: "development with revision", version: "dev", revision: "abcdef123456", want: "dev (abcdef1)"},
		{name: "development without revision", version: "dev", want: "dev"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatVersion(tt.version, tt.revision); got != tt.want {
				t.Fatalf("formatVersion() = %q, want %q", got, tt.want)
			}
		})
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

func TestDHLTemplateFixtures(t *testing.T) {
	for _, tool := range []string{"tesseract", "pdfinfo", "pdftoppm"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is required for the PDF fixture test", tool)
		}
	}
	if _, err := detectLanguages(); err != nil {
		t.Skipf("supported Tesseract language data is required: %v", err)
	}
	referenceScores := map[string]int{}
	for _, role := range []string{"shipping_label", "return_information"} {
		name := "dhl_test_fixture_" + role + ".pdf"
		referenceScores[role] = pdfLabelScore(t, filepath.Join("testdata", "expected", name))
	}

	tests := []struct {
		name string
		file string
	}{
		{name: "PDF", file: "dhl_test_fixture.pdf"},
		{name: "PNG", file: "dhl_test_fixture.png"},
		{name: "JPG", file: "dhl_test_fixture.jpg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := filepath.Join("testdata", tt.file)
			outputDir := t.TempDir()
			if err := run(input, outputDir); err != nil {
				t.Fatal(err)
			}
			scores := map[string]int{}
			for _, role := range []string{"shipping_label", "return_information"} {
				name := "dhl_test_fixture_" + role + ".pdf"
				path := filepath.Join(outputDir, name)
				if _, err := os.Stat(path); err != nil {
					t.Errorf("expected output %q: %v", name, err)
					continue
				}
				scores[role] = pdfLabelScore(t, path)
				if delta := scores[role] - referenceScores[role]; delta < -15 || delta > 15 {
					t.Errorf("%s crop score %d differs from PDF reference score %d", role, scores[role], referenceScores[role])
				}
			}
			shippingScore := scores["shipping_label"]
			returnScore := scores["return_information"]
			if shippingScore < 5 || shippingScore-returnScore < 5 {
				t.Fatalf("fixture output classification scores: shipping=%d, return=%d", shippingScore, returnScore)
			}
		})
	}
}

func TestAmazonPDFAutoDetectFixture(t *testing.T) {
	for _, tool := range []string{"pdfinfo", "pdftoppm", "tesseract"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is required for the Amazon PDF fixture test", tool)
		}
	}
	if _, err := detectLanguages(); err != nil {
		t.Skipf("supported Tesseract language data is required: %v", err)
	}
	input := filepath.Join("testdata", "amazon_test_fixture.pdf")
	for _, tt := range []struct {
		name    string
		typeArg []string
	}{
		{name: "auto"},
		{name: "explicit", typeArg: []string{"amazon"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			outputDir := t.TempDir()
			if err := run(input, outputDir, tt.typeArg...); err != nil {
				t.Fatal(err)
			}
			for _, role := range []string{"shipping_label", "return_authorisation"} {
				name := "amazon_test_fixture_" + role + ".pdf"
				path := filepath.Join(outputDir, name)
				info, err := exec.Command("pdfinfo", path).Output()
				if err != nil {
					t.Fatalf("expected output %q: %v", name, err)
				}
				if !strings.Contains(string(info), "Pages:           1") || !strings.Contains(string(info), "Page size:       419.528 x 595.276 pts") {
					t.Errorf("%q is not a one-page A5 PDF: %s", name, info)
				}
				want := filepath.Join("testdata", "expected", name)
				gotText, err := exec.Command("pdftotext", "-layout", path, "-").Output()
				if err != nil {
					t.Fatalf("extract text from %q: %v", path, err)
				}
				wantText, err := exec.Command("pdftotext", "-layout", want, "-").Output()
				if err != nil {
					t.Fatalf("extract text from %q: %v", want, err)
				}
				if string(gotText) != string(wantText) {
					t.Errorf("%q text differs from its expected PDF", name)
				}
			}
		})
	}
}

func pdfLabelScore(t *testing.T, path string) int {
	t.Helper()
	info, err := exec.Command("pdfinfo", path).Output()
	if err != nil {
		t.Fatalf("pdfinfo %q: %v", path, err)
	}
	if !strings.Contains(string(info), "Pages:           1") || !strings.Contains(string(info), "Page size:       419.528 x 595.276 pts") {
		t.Fatalf("%q is not a one-page A5 PDF", path)
	}
	prefix := filepath.Join(t.TempDir(), "rendered")
	if output, err := exec.Command("pdftoppm", "-f", "1", "-l", "1", "-r", "300", "-png", "-singlefile", path, prefix).CombinedOutput(); err != nil {
		t.Fatalf("render %q: %v: %s", path, err, output)
	}
	file, err := os.Open(prefix + ".png")
	if err != nil {
		t.Fatalf("open rendered %q: %v", path, err)
	}
	im, err := decode(file, "image/png")
	_ = file.Close()
	if err != nil {
		t.Fatalf("decode rendered %q: %v", path, err)
	}
	nrgba := image.NewNRGBA(image.Rect(0, 0, im.Bounds().Dx(), im.Bounds().Dy()))
	draw.Draw(nrgba, nrgba.Bounds(), im, im.Bounds().Min, draw.Src)
	text, _, err := ocr(nrgba)
	if err != nil {
		t.Fatalf("OCR rendered %q: %v", path, err)
	}
	return labelScore(text, barcodeBands(nrgba))
}

func TestLoadRejectsUnsupportedFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.txt")
	if err := os.WriteFile(path, []byte("not an image"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := load(path, t.TempDir()); err == nil {
		t.Fatal("expected unsupported input format error")
	}
}

func TestValidateA4PDFPageSize(t *testing.T) {
	for _, pageInfo := range []string{
		"Page size: 595 x 842 pts (A4)",
		"Page size: 842 x 595 pts (A4)",
	} {
		if err := validateA4PDFPageSize(pageInfo); err != nil {
			t.Errorf("validateA4PDFPageSize(%q): %v", pageInfo, err)
		}
	}
	if err := validateA4PDFPageSize("Page size: 420 x 595 pts (A5)"); err == nil {
		t.Fatal("expected A5 page to be rejected")
	}
	if err := validateA4PDFPageSize("no page size"); err == nil {
		t.Fatal("expected missing page size to be rejected")
	}
}

func TestPublishOverwritesExistingFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source")
	dst := filepath.Join(dir, "output")
	if err := os.WriteFile(src, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := publish(src, dst); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "new" {
		t.Fatalf("published contents = %q, err = %v", got, err)
	}
}
