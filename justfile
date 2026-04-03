# scribe-vision-2 justfile
# Usage: just install && just start

# ─── Variables ───────────────────────────────────────────────────────
GO       := env("GO", "/home/fanzhou.520/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.25.6.linux-amd64/bin/go")
GOPROXY  := env("GOPROXY", "https://proxy.golang.org,direct")
PROJECT  := justfile_directory()
BIN_DIR  := PROJECT / "bin"
TOOLS    := PROJECT / ".tools"
VENV     := PROJECT / ".venv"

# ─── Top-level commands ─────────────────────────────────────────────
# Install everything
install: install-go-deps install-ffmpeg install-python install-browser
    @echo "✅ All dependencies installed."

# Build and start the server
start: build
    @echo "🚀 Starting scribe-vision-2..."
    {{BIN_DIR}}/scribe-vision-2

# ─── Build ───────────────────────────────────────────────────────────
build:
    @mkdir -p {{BIN_DIR}}
    cd {{PROJECT}} && CGO_ENABLED=1 GOPROXY={{GOPROXY}} {{GO}} build -o {{BIN_DIR}}/scribe-vision-2 .

# ─── Go dependencies ────────────────────────────────────────────────
install-go-deps:
    @echo "📦 Installing Go dependencies..."
    cd {{PROJECT}} && GOPROXY={{GOPROXY}} {{GO}} mod tidy
    cd {{PROJECT}} && GOPROXY={{GOPROXY}} {{GO}} mod download
    @echo "✅ Go dependencies installed."

# ─── FFmpeg (static binary, no root needed) ─────────────────────────
install-ffmpeg:
    #!/usr/bin/env bash
    set -euo pipefail
    mkdir -p {{TOOLS}}
    if [ -f "{{TOOLS}}/ffmpeg" ]; then
        echo "✅ FFmpeg already installed."
        exit 0
    fi
    echo "📦 Downloading FFmpeg static binary..."
    ARCHIVE="{{TOOLS}}/ffmpeg-release.tar.xz"
    curl -L -o "$ARCHIVE" \
        "https://johnvansickle.com/ffmpeg/releases/ffmpeg-release-amd64-static.tar.xz"
    echo "📦 Extracting FFmpeg..."
    cd {{TOOLS}}
    tar xf "$ARCHIVE" --strip-components=1 --wildcards '*/ffmpeg' '*/ffprobe'
    rm -f "$ARCHIVE"
    echo "✅ FFmpeg installed to {{TOOLS}}/ffmpeg"

# ─── Python venv + edge-tts (via uv) ────────────────────────────────
install-python: _install-uv
    #!/usr/bin/env bash
    set -euo pipefail
    UV="{{TOOLS}}/bin/uv"
    if [ -d "{{VENV}}" ] && [ -f "{{VENV}}/pyvenv.cfg" ]; then
        echo "📦 Venv exists, ensuring edge-tts is installed..."
        "$UV" pip install --python "{{VENV}}/bin/python" edge-tts
    else
        echo "📦 Creating Python virtual environment..."
        "$UV" venv "{{VENV}}" --python 3.11
        echo "📦 Installing edge-tts..."
        "$UV" pip install --python "{{VENV}}/bin/python" edge-tts
    fi
    echo "✅ Python venv ready at {{VENV}}"

_install-uv:
    #!/usr/bin/env bash
    set -euo pipefail
    mkdir -p {{TOOLS}}
    if [ -f "{{TOOLS}}/bin/uv" ]; then
        echo "✅ uv already installed."
        exit 0
    fi
    echo "📦 Downloading uv..."
    curl -LsSf https://astral.sh/uv/install.sh | env CARGO_HOME="{{TOOLS}}" UV_INSTALL_DIR="{{TOOLS}}" sh
    echo "✅ uv installed to {{TOOLS}}/bin/uv"

# ─── Chromium for rod (headless browser scraping) ────────────────────
install-browser:
    @echo "📦 Chromium for rod: will be auto-downloaded on first run."
    @echo "✅ Browser dependency ready (lazy download)."

# ─── Utility ─────────────────────────────────────────────────────────
clean:
    rm -rf {{BIN_DIR}} {{TOOLS}} {{VENV}}
    @echo "🧹 Cleaned."

dev: build
    {{BIN_DIR}}/scribe-vision-2

test:
    cd {{PROJECT}} && CGO_ENABLED=1 GOPROXY={{GOPROXY}} {{GO}} test ./...

stop:
    pkill scribe-vi