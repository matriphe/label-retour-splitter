# Label Retour Splitter (LRS)

Splits A4 return documents into A5 PDFs (148 × 210 mm). Supports single-page A4 PDFs and JPG/PNG images with an A4-like aspect ratio, plus two-page Amazon return PDFs. It detects file types from their signatures, uses OCR to find rotation, and classifies DHL labels from text and linear barcode patterns.

## Why LRS

Return documents from many German online shops combine the shipping label and return information on one A4 sheet. I made LRS to split them so I can print only the shipping label on A5 sticker paper and attach it to the parcel, without printing the whole page. It can also split A4 shipping labels bought directly from DHL when they include shipment details alongside the label.

Example input and outputs:

| Example | Document |
| --- | --- |
| A4 input | ![Dummy A4 return document](assets/DHL_Retoure_Dummy.jpeg) |
| A5 shipping label | ![Dummy A5 shipping label](assets/DHL_Retoure_Dummy_shipping_label.jpg) |
| A5 return information | ![Dummy A5 return information](assets/DHL_Retoure_Dummy_return_information.jpg) |
| Amazon A4 input, page 1 | [![Dummy mailing instructions and return label](assets/Amazon_Retoure_Dummy_A4_page_1.jpg)](testdata/amazon_test_fixture.pdf) |
| Amazon A4 input, page 2 | [![Dummy return authorisation](assets/Amazon_Retoure_Dummy_A4_page_2.jpg)](testdata/amazon_test_fixture.pdf) |
| Amazon A5 shipping label | [![Dummy shipping label produced by LRS](assets/Amazon_Retoure_Dummy_A5_shipping_label.jpg)](testdata/expected/amazon_test_fixture_shipping_label.pdf) |
| Amazon A5 return authorisation | [![Dummy return authorisation produced by LRS](assets/Amazon_Retoure_Dummy_A5_return_authorisation.jpg)](testdata/expected/amazon_test_fixture_return_authorisation.pdf) |

## Dependencies

- Go 1.22 or later. No third-party Go modules are required.
- Tesseract OCR with English (`eng`) or German (`deu`) data. The app tries installed supported languages and uses the highest-confidence result.
- Poppler (`pdfinfo` and `pdftoppm`) for PDFs. JPG and PNG inputs do not need Poppler.

Ubuntu/Debian:

```sh
sudo apt install tesseract-ocr tesseract-ocr-deu tesseract-ocr-eng poppler-utils
```

macOS (Homebrew):

```sh
brew install tesseract tesseract-lang poppler
```

Windows: install Tesseract and Poppler, add them to PATH, and install the needed language data. Check with `tesseract --list-langs`, `pdftoppm -v`, and `pdfinfo -v`. Windows has not been tested.

## Build and run

The Go module is `github.com/matriphe/label-retour-splitter`; the executable is `lrs`.

```sh
go build -o lrs .
./lrs document.jpg
./lrs document.png
./lrs document.pdf
./lrs --type=amazon document.pdf
./lrs -out output document.jpg
```

On Windows, run `go build -o lrs.exe .` followed by `.\lrs.exe document.jpg`. You can also run without building first: `go run . document.jpg`.

## Docker

Build the image locally:

```sh
docker build -t lrs-base:local -f docker/base.Dockerfile .
docker build --build-context runtime=docker-image://lrs-base:local -t lrs:local -f docker/Dockerfile .
docker run --rm -v "$PWD:/data" lrs:local /data/document.pdf
```

The `lrs-base` image is based on Debian Trixie Slim and installs Poppler (`pdfinfo`, `pdftoppm`) for PDF inspection/rendering and Tesseract for OCR. The app image reuses it as its runtime, so those dependencies are not installed again.

The app prints its version at startup. Local builds show `dev` and the short Git revision when available. Set a Docker build version with `--build-arg APP_VERSION=0.1.0`. Published images use the same SemVer as their image and Git tags.

On macOS, start Docker Desktop and run the same command. The Linux AMD64/ARM64 image supports Intel and Apple Silicon Macs. The mounted folder contains the input and output PDFs. To change the output folder, pass `-out /data/output` before the input path. The image includes Tesseract with English/German data and Poppler.

The `build-docker` GitHub Actions workflow uses the same Docker Bake targets on pull requests and pushes to `main`. It caches the dependency base and app build separately. Pull requests build without publishing; successful pushes to `main` publish Linux AMD64/ARM64 images to `ghcr.io/matriphe/lrs`. Releases start at `0.1.0` and increment the patch number. Each release gets a matching `v` Git tag, and `latest` points to the newest release. Pull the image with:

```sh
docker pull ghcr.io/matriphe/lrs:latest
docker run --rm -v "$PWD:/data" ghcr.io/matriphe/lrs:latest /data/document.pdf
```

Make the GHCR package public to allow unauthenticated pulls.

Output names use the input filename without its extension; spaces and punctuation become underscores. For `my document.jpg`, the existing Retour flow outputs `my_document_shipping_label.pdf` and `my_document_return_information.pdf`. Uncertain DHL classifications use `part_1_needs_review.pdf` and `part_2_needs_review.pdf`. Existing outputs are overwritten.

Two-page Amazon return PDFs are detected automatically or can be selected with `--type=amazon`; the first page is cropped to the shipping label, OCR detects its orientation, and the label is centered at 90% of A5. The second page becomes the Return Authorisation PDF. Outputs are named `*_shipping_label.pdf` and `*_return_authorisation.pdf`. The fake two-page example shown above is [`testdata/amazon_test_fixture.pdf`](testdata/amazon_test_fixture.pdf). It uses fictional names and addresses, dummy tracking details, and nonfunctional barcode art; it is invalid for shipping. The output previews above are generated from this same fixture.

## Options

`-out` sets the output folder. By default, outputs go beside the input. Rotation and label position are detected automatically; PDF rendering uses the built-in DPI.

## How it works and limitations

1. Detects JPEG, PNG, or PDF by file signature. Standard PDFs must contain exactly one A4 page; Amazon PDFs must contain exactly two A4 pages. Page sizes are measured in PDF points. JPG/PNG dimensions must have an A4-like ratio (1.25–1.60) and stay under 50 MP; raster files do not reliably encode physical page size.
2. Splits standard return documents at the midpoint of the image's long side. It does not correct perspective or skew, or find an offset cut line. Amazon documents use a template-specific crop on the first page and keep the second page as return information.
3. Tests rotations of 0/90/180/270 with Tesseract and selects the highest OCR score. Both halves of a standard document are assumed to share an orientation. Amazon shipping label orientation is detected separately.
4. Scores DHL terms such as Leitcode/Routingcode, DHL Retoure, and Sendungsinformation für Ihre Unterlagen, plus visible linear barcode stripes. QR codes alone do not identify a shipping label. The app does not decode barcodes or verify tracking numbers, validity, or scanner readability. Check results before printing, especially for other templates.
5. Saves A5 PDFs with the content's orientation and aspect ratio. JPEGs are not recompressed; other decoded images use lossless Flate compression. Source PDFs are rasterized, so text and vectors are no longer editable or searchable. Print at Actual Size / 100%.

The app makes no network connections. OCR runs locally, and temporary files are deleted after normal completion. Personal documents are not included with the app.

## Tests

Run `go test ./...` to check splitting, rotation, classification, and PDF output. Integration tests cover JPG, PNG, and PDF fixtures, including fake Amazon documents with dummy data. Tesseract and Poppler are required. Other carriers, skewed photos, and barcode types are not covered.
