package main

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Defaults and fixed limits for CLI options and processing.
const (
	// maxPixels caps image size in pixels to limit memory use.
	maxPixels = 50_000_000
	// renderDPI sets the resolution used to rasterize PDF input.
	renderDPI = 300
	// firstPDFPage selects the only supported page in a single-page PDF.
	firstPDFPage = "1"
	// maxConcurrentOCR limits simultaneous OCR jobs to control CPU and memory use.
	maxConcurrentOCR = 2
)

var version = "dev"

func appVersion() string {
	revision := ""
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				revision = setting.Value
				break
			}
		}
	}
	return formatVersion(version, revision)
}

func formatVersion(version, revision string) string {
	if version != "dev" {
		return version
	}
	if len(revision) > 7 {
		revision = revision[:7]
	}
	if revision == "" {
		return "dev"
	}
	return "dev (" + revision + ")"
}

type result struct {
	im                   *image.NRGBA
	text                 string
	quality, score, bars int
	err                  error
}
type pair struct {
	angle   int
	halves  [2]result
	quality int
}

func main() {
	output := flag.String("out", "", "output folder (defaults to the input file's folder)")
	typeFlag := flag.String("type", "auto", "document type: auto or amazon")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [-out folder] [--type=amazon] input.jpg|input.png|input.pdf\n", os.Args[0])
		flag.PrintDefaults()
	}
	fmt.Fprintf(flag.CommandLine.Output(), "LRS version: %s\n", appVersion())
	flag.Parse()
	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	input := flag.Arg(0)
	if *typeFlag != "auto" && *typeFlag != "amazon" {
		fmt.Fprintln(os.Stderr, "Error: -type must be auto or amazon")
		os.Exit(2)
	}
	if *output == "" {
		*output = filepath.Dir(input)
	}
	if err := run(input, *output, *typeFlag); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func run(path, output string, documentType ...string) error {
	tmp, e := os.MkdirTemp("", "lrs-*")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	amazon := isTwoPagePDF(path)
	if len(documentType) > 0 && documentType[0] == "amazon" {
		amazon = true
	}
	if amazon {
		return splitAmazonPDF(path, output, tmp)
	}
	if _, e := exec.LookPath("tesseract"); e != nil {
		return errors.New("Tesseract not found; install Tesseract to detect rotation and label position")
	}
	im, kind, e := load(path, tmp)
	if e != nil {
		return e
	}
	fmt.Printf("Input: %s, %d × %d px\n", kind, im.Bounds().Dx(), im.Bounds().Dy())
	halves, e := split(im)
	if e != nil {
		return e
	}
	// OCR jobs are limited to two concurrently to avoid excessive CPU and RAM use.
	angles := []int{0, 90, 180, 270}
	pairs := make([]pair, len(angles))
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxConcurrentOCR)
	for i, a := range angles {
		pairs[i].angle = a
		for h := 0; h < 2; h++ {
			wg.Add(1)
			go func(i, h, a int) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				r := result{im: rotate(halves[h], a)}
				r.bars = barcodeBands(r.im)
				r.text, r.quality, r.err = ocr(r.im)
				r.score = labelScore(r.text, r.bars)
				pairs[i].halves[h] = r
			}(i, h, a)
		}
	}
	wg.Wait()
	best := 0
	for i := range pairs {
		p := &pairs[i]
		for _, r := range p.halves {
			if r.err != nil {
				return r.err
			}
			p.quality += r.quality
		}
		if p.quality > pairs[best].quality {
			best = i
		}
	}
	p := pairs[best]
	fmt.Printf("Rotation: %d° clockwise\n", p.angle)
	runner := -1
	for i, v := range pairs {
		if i != best && v.quality > runner {
			runner = v.quality
		}
	}
	if p.quality < 30 || p.quality-runner < 12 {
		fmt.Fprintln(os.Stderr, "Warning: OCR orientation is uncertain; check the output.")
	}
	for i, r := range p.halves {
		fmt.Printf("Part %d: label score=%d, linear barcode bands=%d, OCR score=%d\n", i+1, r.score, r.bars, r.quality)
	}
	label := -1
	a, b := p.halves[0].score, p.halves[1].score
	if a >= 5 && a-b >= 5 {
		label = 0
	}
	if b >= 5 && b-a >= 5 {
		label = 1
	}
	prefix := filePrefix(path)
	names := [2]string{prefix + "_part_1_needs_review.pdf", prefix + "_part_2_needs_review.pdf"}
	if label >= 0 {
		names[label] = prefix + "_shipping_label.pdf"
		names[1-label] = prefix + "_return_information.pdf"
		fmt.Printf("Shipping label: part %d\n", label+1)
	} else {
		fmt.Fprintln(os.Stderr, "Warning: the label could not be identified. Both parts were saved; check them before printing.")
	}
	if e = os.MkdirAll(output, 0755); e != nil {
		return e
	}
	paths := [2]string{filepath.Join(output, names[0]), filepath.Join(output, names[1])}
	// Render both files to temporary files before publishing either result.
	for i, r := range p.halves {
		if e = writePDF(filepath.Join(tmp, names[i]), r.im); e != nil {
			return e
		}
	}
	for i, n := range names {
		if e = publish(filepath.Join(tmp, n), paths[i]); e != nil {
			return e
		}
		fmt.Println("PDF:", paths[i])
	}
	return nil
}

func splitAmazonShippingPDF(path, output, tmp string) error {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		return errors.New("Amazon shipping label extraction requires Poppler (pdftoppm)")
	}
	_, err := exec.LookPath("pdfinfo")
	if err != nil {
		return errors.New("Amazon shipping label extraction requires Poppler (pdfinfo)")
	}
	if _, err := exec.LookPath("tesseract"); err != nil {
		return errors.New("Amazon label orientation detection requires Tesseract")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	info, err := exec.Command("pdfinfo", abs).Output()
	if err != nil {
		return fmt.Errorf("pdfinfo failed to inspect the PDF: %w", err)
	}
	if err := validateA4PDFPageSize(string(info)); err != nil {
		return err
	}
	// This Amazon template places the mailing label sideways inside page 1's dashed cutout.
	outputName := filePrefix(path) + "_shipping_label.pdf"
	tmpOutput := filepath.Join(tmp, outputName)
	prefix := filepath.Join(tmp, "amazon-page")
	cmd := exec.Command("pdftoppm", "-f", "1", "-l", "1", "-r", strconv.Itoa(renderDPI), "-png", "-singlefile", abs, prefix)
	if msg, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pdftoppm failed to render page 1: %w: %s", err, strings.TrimSpace(string(msg)))
	}
	f, err := os.Open(prefix + ".png")
	if err != nil {
		return err
	}
	source, err := decode(f, "image/png")
	_ = f.Close()
	if err != nil {
		return err
	}
	page := image.NewNRGBA(image.Rect(0, 0, source.Bounds().Dx(), source.Bounds().Dy()))
	draw.Draw(page, page.Bounds(), source, source.Bounds().Min, draw.Src)
	// Crop inside the dashed cut line around the DHL label.
	crop := image.Rect(page.Bounds().Dx()*42/596, page.Bounds().Dy()*412/842, page.Bounds().Dx()*554/596, page.Bounds().Dy()*770/842)
	label := image.NewNRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
	draw.Draw(label, label.Bounds(), page, crop.Min, draw.Src)
	label, angle, err := orientLabel(label)
	if err != nil {
		return err
	}
	fmt.Printf("Shipping label rotation: %d° clockwise\n", angle)
	if err := writePDF(tmpOutput, label, 0.9); err != nil {
		return err
	}
	if err := os.MkdirAll(output, 0755); err != nil {
		return err
	}
	dst := filepath.Join(output, outputName)
	if err := publish(tmpOutput, dst); err != nil {
		return err
	}
	fmt.Println("PDF:", dst)
	return nil
}

func orientLabel(im *image.NRGBA) (*image.NRGBA, int, error) {
	bestAngle, bestQuality := 0, -1
	var best *image.NRGBA
	for _, angle := range []int{0, 90, 180, 270} {
		candidate := rotate(im, angle)
		_, quality, err := ocr(candidate)
		if err != nil {
			return nil, 0, err
		}
		if quality > bestQuality {
			best, bestAngle, bestQuality = candidate, angle, quality
		}
	}
	if bestQuality < 20 {
		return nil, 0, errors.New("could not determine Amazon shipping label orientation")
	}
	return best, bestAngle, nil
}

func isTwoPagePDF(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 5)
	if _, err = io.ReadFull(f, head); err != nil || string(head) != "%PDF-" {
		return false
	}
	info, err := exec.Command("pdfinfo", path).Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(info), "\n") {
		var pages int
		if _, err := fmt.Sscanf(line, "Pages: %d", &pages); err == nil {
			return pages == 2
		}
	}
	return false
}

func splitAmazonPDF(path, output, tmp string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if !isTwoPagePDF(abs) {
		return errors.New("Amazon return PDF must contain exactly two pages")
	}
	for page := 1; page <= 2; page++ {
		pageInfo, err := exec.Command("pdfinfo", "-f", strconv.Itoa(page), "-l", strconv.Itoa(page), abs).Output()
		if err != nil {
			return fmt.Errorf("pdfinfo failed to inspect page %d: %w", page, err)
		}
		if err = validateA4PageInfo(string(pageInfo), page); err != nil {
			return fmt.Errorf("page %d: %w", page, err)
		}
	}
	if err := splitAmazonShippingPDF(path, output, tmp); err != nil {
		return err
	}
	prefix := filepath.Join(tmp, "amazon-page")
	page := 2
	pagePrefix := fmt.Sprintf("%s-%d", prefix, page)
	cmd := exec.Command("pdftoppm", "-f", strconv.Itoa(page), "-l", strconv.Itoa(page), "-r", strconv.Itoa(renderDPI), "-png", "-singlefile", abs, pagePrefix)
	if msg, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pdftoppm failed to render page %d: %w: %s", page, err, strings.TrimSpace(string(msg)))
	}
	f, err := os.Open(pagePrefix + ".png")
	if err != nil {
		return err
	}
	im, err := decode(f, "image/png")
	_ = f.Close()
	if err != nil {
		return err
	}
	authorisation := image.NewNRGBA(image.Rect(0, 0, im.Bounds().Dx(), im.Bounds().Dy()))
	draw.Draw(authorisation, authorisation.Bounds(), im, im.Bounds().Min, draw.Src)
	name := filePrefix(path) + "_return_authorisation.pdf"
	if err := writePDF(filepath.Join(tmp, name), authorisation); err != nil {
		return err
	}
	if err := os.MkdirAll(output, 0755); err != nil {
		return err
	}
	dst := filepath.Join(output, name)
	if err := publish(filepath.Join(tmp, name), dst); err != nil {
		return err
	}
	fmt.Println("PDF:", dst)
	return nil
}

func validateA4PageInfo(info string, page int) error {
	prefix := fmt.Sprintf("Page    %d size:", page)
	for _, line := range strings.Split(info, "\n") {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		var w, h float64
		if _, err := fmt.Sscanf(line, prefix+" %f x %f pts", &w, &h); err != nil {
			break
		}
		if (math.Abs(w-595.28) <= 2 && math.Abs(h-841.89) <= 2) ||
			(math.Abs(w-841.89) <= 2 && math.Abs(h-595.28) <= 2) {
			return nil
		}
		return fmt.Errorf("input PDF page must be A4 (found %.0f × %.0f pt)", w, h)
	}
	return errors.New("could not determine input PDF page size")
}

func filePrefix(path string) string {
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	var b strings.Builder
	separator := false
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			separator = false
		} else if !separator {
			b.WriteByte('_')
			separator = true
		}
	}
	if prefix := strings.Trim(b.String(), "_"); prefix != "" {
		return prefix
	}
	return "input"
}

func load(path, tmp string) (image.Image, string, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, "", e
	}
	defer f.Close()
	head := make([]byte, 512)
	n, e := io.ReadFull(f, head)
	if e != nil && e != io.ErrUnexpectedEOF && e != io.EOF {
		return nil, "", e
	}
	head = head[:n]
	kind := http.DetectContentType(head)
	if bytes.HasPrefix(head, []byte("%PDF-")) {
		kind = "application/pdf"
	}
	switch kind {
	case "application/pdf":
		abs, e := filepath.Abs(path)
		if e != nil {
			return nil, kind, e
		}
		for _, tool := range []string{"pdfinfo", "pdftoppm"} {
			if _, e := exec.LookPath(tool); e != nil {
				return nil, kind, fmt.Errorf("PDF input requires Poppler (%s); install Poppler: %w", tool, e)
			}
		}
		info, e := exec.Command("pdfinfo", abs).Output()
		if e != nil {
			return nil, kind, fmt.Errorf("pdfinfo failed to inspect the PDF: %w", e)
		}
		pages := 0
		for _, line := range strings.Split(string(info), "\n") {
			if _, e := fmt.Sscanf(line, "Pages: %d", &pages); e == nil {
				break
			}
		}
		if pages != 1 {
			return nil, kind, fmt.Errorf("input PDF must contain exactly one page (found %d)", pages)
		}
		if e = validateA4PDFPageSize(string(info)); e != nil {
			return nil, kind, e
		}
		prefix := filepath.Join(tmp, "page")
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "pdftoppm", "-f", firstPDFPage, "-l", firstPDFPage, "-r", strconv.Itoa(renderDPI), "-png", "-singlefile", abs, prefix)
		if msg, e := cmd.CombinedOutput(); e != nil {
			return nil, kind, fmt.Errorf("pdftoppm failed to render the PDF page: %w: %s", e, strings.TrimSpace(string(msg)))
		}
		f2, e := os.Open(prefix + ".png")
		if e != nil {
			return nil, kind, fmt.Errorf("PDF page 1 is unavailable: %w", e)
		}
		defer f2.Close()
		im, e := decode(f2, "image/png")
		return im, "PDF", e
	case "image/jpeg", "image/png":
		if _, e = f.Seek(0, 0); e != nil {
			return nil, kind, e
		}
		im, e := decode(f, kind)
		return im, kind, e
	default:
		return nil, kind, fmt.Errorf("unsupported format: %s; use JPEG, PNG, or PDF", kind)
	}
}

func validateA4PDFPageSize(info string) error {
	for _, line := range strings.Split(info, "\n") {
		if !strings.HasPrefix(line, "Page size:") {
			continue
		}
		var w, h float64
		if _, err := fmt.Sscanf(line, "Page size: %f x %f pts", &w, &h); err != nil {
			break
		}
		if (math.Abs(w-595.28) <= 2 && math.Abs(h-841.89) <= 2) ||
			(math.Abs(w-841.89) <= 2 && math.Abs(h-595.28) <= 2) {
			return nil
		}
		return fmt.Errorf("input PDF page must be A4 (found %.0f × %.0f pt)", w, h)
	}
	return errors.New("could not determine input PDF page size")
}

func decode(f *os.File, kind string) (image.Image, error) {
	var cfg image.Config
	var e error
	if kind == "image/png" {
		cfg, e = png.DecodeConfig(f)
	} else {
		cfg, e = jpeg.DecodeConfig(f)
	}
	if e != nil {
		return nil, e
	}
	if cfg.Width < 2 || cfg.Height < 2 || int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		return nil, errors.New("invalid image dimensions or image exceeds 50 megapixels")
	}
	if _, e = f.Seek(0, 0); e != nil {
		return nil, e
	}
	if kind == "image/png" {
		return png.Decode(f)
	}
	return jpeg.Decode(f)
}

func detectLanguages() ([]string, error) {
	output, err := exec.Command("tesseract", "--list-langs").Output()
	if err != nil {
		return nil, fmt.Errorf("could not list Tesseract languages: %w", err)
	}
	installed := map[string]bool{}
	for _, line := range strings.Split(string(output), "\n") {
		installed[strings.TrimSpace(line)] = true
	}
	var langs []string
	for _, lang := range []string{"eng", "deu"} {
		if installed[lang] {
			langs = append(langs, lang)
		}
	}
	if len(langs) == 0 {
		return nil, errors.New("no supported Tesseract language data installed; install English (eng) or German (deu) data")
	}
	return langs, nil
}

func split(im image.Image) ([2]*image.NRGBA, error) {
	b := im.Bounds()
	w, h := b.Dx(), b.Dy()
	var out [2]*image.NRGBA
	ratio := float64(max(w, h)) / float64(min(w, h))
	if ratio < 1.25 || ratio > 1.60 {
		return out, fmt.Errorf("input aspect ratio %.3f is not close to A4 (about 1.414); crop the image first", ratio)
	}
	rects := [2]image.Rectangle{}
	if w >= h {
		m := b.Min.X + w/2
		rects = [2]image.Rectangle{image.Rect(b.Min.X, b.Min.Y, m, b.Max.Y), image.Rect(m, b.Min.Y, b.Max.X, b.Max.Y)}
	} else {
		m := b.Min.Y + h/2
		rects = [2]image.Rectangle{image.Rect(b.Min.X, b.Min.Y, b.Max.X, m), image.Rect(b.Min.X, m, b.Max.X, b.Max.Y)}
	}
	for i, r := range rects {
		dst := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
		draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
		draw.Draw(dst, dst.Bounds(), im, r.Min, draw.Over)
		out[i] = dst
	}
	return out, nil
}

func rotate(src *image.NRGBA, a int) *image.NRGBA {
	if a == 0 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	nw, nh := w, h
	if a == 90 || a == 270 {
		nw, nh = h, w
	}
	dst := image.NewNRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch a {
			case 90:
				dx, dy = h-1-y, x
			case 180:
				dx, dy = w-1-x, h-1-y
			case 270:
				dx, dy = y, w-1-x
			}
			s := y*src.Stride + x*4
			d := dy*dst.Stride + dx*4
			copy(dst.Pix[d:d+4], src.Pix[s:s+4])
		}
	}
	return dst
}

func ocr(im *image.NRGBA) (string, int, error) {
	langs, err := detectLanguages()
	if err != nil {
		return "", 0, err
	}
	bestText, bestQuality := "", -1
	for _, lang := range langs {
		text, quality, err := ocrWithLanguage(im, lang)
		if err != nil {
			return "", 0, err
		}
		if quality > bestQuality {
			bestText, bestQuality = text, quality
		}
	}
	return bestText, bestQuality, nil
}

func ocrWithLanguage(im *image.NRGBA, lang string) (string, int, error) {
	var b bytes.Buffer
	if e := png.Encode(&b, im); e != nil {
		return "", 0, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tesseract", "stdin", "stdout", "-l", lang, "--psm", "11", "tsv")
	cmd.Stdin = &b
	cmd.Env = append(os.Environ(), "OMP_THREAD_LIMIT=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, e := cmd.Output()
	if e != nil {
		return "", 0, fmt.Errorf("OCR failed: %w: %s", e, strings.TrimSpace(stderr.String()))
	}
	var words []string
	quality := 0
	scan := bufio.NewScanner(bytes.NewReader(output))
	scan.Buffer(make([]byte, 4096), 1024*1024)
	for scan.Scan() {
		fields := strings.SplitN(scan.Text(), "\t", 12)
		if len(fields) != 12 || fields[0] != "5" {
			continue
		}
		conf, e := strconv.ParseFloat(fields[10], 64)
		if e != nil || conf < 30 {
			continue
		}
		word := strings.TrimSpace(fields[11])
		if word == "" {
			continue
		}
		words = append(words, word)
		letters := 0
		for _, c := range word {
			if unicode.IsLetter(c) {
				letters++
			}
		}
		if conf >= 50 && letters >= 2 {
			quality += int(float64(min(letters, 15)) * conf / 100)
		}
	}
	if e := scan.Err(); e != nil {
		return "", 0, e
	}
	txt := normalize(strings.Join(words, " "))
	return txt, quality + orientationKeywords(txt), nil
}

func normalize(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return ' '
	}, s)), " ")
}

var positive = map[string]int{"leitcode": 9, "routingcode": 9, "abrechnungsnr": 5, "abrechnungsnummer": 5, "dhl retoure": 7, "retoure gkp": 4, "shipping label": 7, "routing code": 8, "sendungsnummer": 1, "tracking number": 1}
var negative = map[string]int{"sendungsinformation": 9, "ihre unterlagen": 8, "annahmestellen": 8, "retourenlabel ausdrucken": 10, "dhl druckt für sie": 9, "qr code nicht lesbar": 9, "gültigkeit": 5, "sie drucken selbst": 7, "return instructions": 10, "print your label": 6}

func orientationKeywords(s string) int {
	n := 0
	for k := range positive {
		if strings.Contains(s, k) {
			n += 10
		}
	}
	for k := range negative {
		if strings.Contains(s, k) {
			n += 10
		}
	}
	return n
}
func labelScore(s string, bars int) int {
	n := min(bars, 4) * 5
	for k, v := range positive {
		if strings.Contains(s, k) {
			n += v
		}
	}
	for k, v := range negative {
		if strings.Contains(s, k) {
			n -= v
		}
	}
	return n
}

// Detect 1D barcode-like bands by many horizontal transitions that persist
// over vertically separated scanlines. This is a heuristic, not a decoder.
func barcodeBands(im *image.NRGBA) int {
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	if w < 100 || h < 100 {
		return 0
	}
	dy := max(3, h/65)
	step := max(1, h/500)
	minBand := max(4, h/55)
	bands, start := 0, -1
	dark := func(x, y int) bool {
		i := y*im.Stride + x*4
		return 299*int(im.Pix[i])+587*int(im.Pix[i+1])+114*int(im.Pix[i+2]) < 128000
	}
	for y := 0; y < h-dy; y += step {
		trans, ink, union, diff := 0, 0, 0, 0
		prev := false
		for x := 0; x < w; x++ {
			a, b := dark(x, y), dark(x, y+dy)
			if a != prev {
				trans++
				prev = a
			}
			if a {
				ink++
			}
			if a || b {
				union++
			}
			if a != b {
				diff++
			}
		}
		good := trans >= 42 && ink >= w/12 && union > 0 && diff*100 <= union*14
		if good {
			if start < 0 {
				start = y
			}
		} else if start >= 0 {
			if y-start >= minBand {
				bands++
			}
			start = -1
		}
	}
	if start >= 0 && h-dy-start >= minBand {
		bands++
	}
	return bands
}

// Minimal single-page PDF writer. Flate compression preserves decoded pixel
// values without another lossy JPEG encoding; physical dimensions use mm.
func writePDF(path string, im *image.NRGBA, pageScale ...float64) error {
	mmW, mmH := 148.0, 210.0
	w, h := im.Bounds().Dx(), im.Bounds().Dy()
	if w > h {
		mmW, mmH = mmH, mmW
	}
	pw, ph := mmW*72/25.4, mmH*72/25.4
	scale := min(pw/float64(w), ph/float64(h))
	iw, ih := float64(w)*scale, float64(h)*scale
	if len(pageScale) > 0 {
		iw, ih = pw*pageScale[0], ph*pageScale[0]
	}
	var pixels bytes.Buffer
	z := zlib.NewWriter(&pixels)
	row := make([]byte, w*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*im.Stride + x*4
			copy(row[x*3:x*3+3], im.Pix[i:i+3])
		}
		if _, e := z.Write(row); e != nil {
			return e
		}
	}
	if e := z.Close(); e != nil {
		return e
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	offsets := []int{0}
	obj := func(n int, s string) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, s)
	}
	stream := func(n int, dict string, data []byte) {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n<< %s /Length %d >>\nstream\n", n, dict, len(data))
		b.Write(data)
		b.WriteString("\nendstream\nendobj\n")
	}
	obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	obj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	obj(3, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.6f %.6f] /Resources << /XObject << /Im0 4 0 R >> >> /Contents 5 0 R >>", pw, ph))
	stream(4, fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode /Interpolate false", w, h), pixels.Bytes())
	stream(5, "", []byte(fmt.Sprintf("q\n%.6f 0 0 %.6f %.6f %.6f cm\n/Im0 Do\nQ\n", iw, ih, (pw-iw)/2, (ph-ih)/2)))
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, o := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return os.WriteFile(path, b.Bytes(), 0600)
}

func publish(src, dst string) error {
	in, e := os.Open(src)
	if e != nil {
		return e
	}
	defer in.Close()
	out, e := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if e != nil {
		return e
	}
	_, e = io.Copy(out, in)
	ce := out.Close()
	if e != nil {
		_ = os.Remove(dst)
		return e
	}
	if ce != nil {
		_ = os.Remove(dst)
		return ce
	}
	return nil
}
