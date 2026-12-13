FROM debian:trixie-slim

# Poppler provides pdfinfo and pdftoppm for Amazon label extraction and PDF rendering.
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
        ca-certificates \
        poppler-utils \
        tesseract-ocr \
        tesseract-ocr-deu \
        tesseract-ocr-eng \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /data
