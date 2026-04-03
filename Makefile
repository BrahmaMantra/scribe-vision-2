GO = go
BINARY = bin/scribe-vision-2

.PHONY: build run clean check deps

build:
	$(GO) build -o $(BINARY) .

run: build
	./$(BINARY)

clean:
	rm -rf bin/

check:
	@command -v ffmpeg || echo "WARNING: FFmpeg not found"
	@command -v edge-tts || echo "WARNING: edge-tts not found"

deps:
	$(GO) mod tidy
	pip install edge-tts
