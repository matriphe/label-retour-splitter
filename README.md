# Label Retour Splitter (LRS) — Go CLI

Splits one A4 page into two A5 PDFs. It detects the input format from the file signature rather than the extension, uses OCR to determine rotation, and classifies DHL labels using keywords and linear barcode patterns. PDF input must be a single physically A4 page; JPG/PNG input must have an aspect ratio close to A4. Output is A5 (148 × 210 mm).

## Dependencies

- Go 1.22 or later (no third-party Go modules required).
- Tesseract OCR with English (`eng`) and/or German (`deu`) language data. OCR tries the supported installed language packs and selects the result with the highest confidence.
- Poppler (`pdfinfo` and `pdftoppm`) for PDF input. The app uses `pdfinfo` to enforce the one-page limit and `pdftoppm` to render the page. JPG and PNG files do not require Poppler.

Ubuntu/Debian:

```sh
sudo apt install tesseract-ocr tesseract-ocr-deu tesseract-ocr-eng poppler-utils
```

macOS (Homebrew):

```sh
brew install tesseract tesseract-lang poppler
```

Windows: install Tesseract and Poppler, add their executable folders to PATH, and install the desired Tesseract language data. Check with `tesseract --list-langs`, `pdftoppm -v`, and `pdfinfo -v`. Windows has not been tested in this environment.

## Build and run

Project name: `label-retour-splitter`. Executable name: `lrs`.

```sh
go build -o lrs .
./lrs document.jpg
./lrs document.png
./lrs document.pdf
./lrs -out output document.jpg
```

On Windows, run `go build -o lrs.exe .` followed by `.\lrs.exe document.jpg`. You can also run without building first: `go run . document.jpg`.

## Docker

Build the image locally:

```sh
docker build -t lrs .
docker run --rm -v "$PWD:/data" lrs /data/document.pdf
```

The app prints its version at startup. Local builds default to `dev` and include the short Git revision when Go build metadata is available. To set a specific version in a Docker build, pass `--build-arg APP_VERSION=0.1.0`; the published image receives the same SemVer as its image and Git release tags.

On macOS, start Docker Desktop and run the same command from Terminal. The published Linux AMD64/ARM64 image runs natively on Intel Macs and Apple Silicon Macs. The mounted folder makes the input visible inside the container and keeps the output PDFs on the host beside the input. To choose another output folder, pass `-out /data/output` before the input path. The image includes Tesseract with English/German data and Poppler.

The `build-docker` GitHub Actions workflow runs tests first on pull requests and pushes to `main`/`master`. It builds, but does not publish, the image for pull requests. Only a successful push/merge to `master` publishes Linux AMD64/ARM64 images to `ghcr.io/<owner>/lrs`. Versioning starts at `0.1.0` and increments the patch number on each successful push to `master`; matching Git tags are created as `v0.1.0`, `v0.1.1`, and so on. The `latest` image tag is updated on `master`. Pull the published image with:

```sh
docker pull ghcr.io/<owner>/lrs:latest
docker run --rm -v "$PWD:/data" ghcr.io/<owner>/lrs:latest /data/document.pdf
```

Make the GHCR package public to allow pulls without authenticating to `ghcr.io`.

Output filenames start with the input filename (without its extension), with spaces and other punctuation replaced by underscores. For `my document.jpg`, outputs are `my_document_shipping_label.pdf` and `my_document_return_information.pdf`. If detection is uncertain, the names end in `part_1_needs_review.pdf` and `part_2_needs_review.pdf`. Existing files with those names are overwritten.

## Options

The only option is `-out`, which sets the output folder. If omitted, the input file's folder is used. Rotation and label position are detected automatically; PDF rendering uses the built-in DPI setting.

## How it works and limitations

1. Reads the JPEG/PNG/PDF signature. A PDF must contain exactly one physically A4 page, checked in PDF points. Poppler renders that page. JPG/PNG dimensions must have a ratio close to A4, between 1.25 and 1.60, and be no larger than 50 MP; raster images do not reliably specify their physical page size.
2. Splits exactly at the midpoint of the long side: left/right or top/bottom. It does not detect perspective, correct skew, or detect an offset cut line.
3. Tests rotations of 0/90/180/270 with Tesseract and takes the highest OCR score from the two halves. Both halves are assumed to have the same orientation.
4. Scores each half using DHL terms (for example, Leitcode/Routingcode, DHL Retoure, and Sendungsinformation für Ihre Unterlagen) and the number of linear barcode stripes detected visually. A QR code alone does not establish that a half contains a shipping label. This is not a barcode decoder and does not verify tracking numbers, validity, or scanner readability. Other templates may be classified incorrectly; always check the output before printing.
5. Saves PDFs at A5, with orientation following the content and the image aspect ratio preserved. JPEG images are not recompressed; decoded images are compressed losslessly with Flate. Original PDFs are rasterized, so their text and vector content is no longer editable or searchable. Print at Actual Size / 100%.

The application makes no network connections. OCR runs locally. Temporary files are deleted after normal completion. The application does not include users' personal documents.

## Tests

`go test ./...` tests splitting, rotation, classification scores, signature detection, and PDF dimensions. `testdata/dhl_test_fixture.pdf`, `.png`, and `.jpg` are synthetic, prominently marked as invalid for shipping, and contain dummy QR and barcode data. `testdata/expected/` contains the reference shipping and return crop PDFs. When Tesseract and Poppler are installed, table-driven integration tests process all three formats, compare each cropped PDF's classification score to its reference, and check that every output is a one-page A5 PDF. Other carrier templates, skewed photos, and all barcode types have not been tested.
