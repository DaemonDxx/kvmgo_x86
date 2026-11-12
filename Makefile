BINARY ?= kvmd
OUT    ?= bin
ARGS   ?=
VNC_PHASES ?= base,auth,input,fallback,http,h264

GOLDEN_DIR           ?= internal/apps/kvmd/testdata/golden
GOLDEN_CAPTURE_IMAGE ?= pikvmgo-golden-capture
GOLDEN_KVMD_DIR      ?= ../kvmd

.PHONY: all build gen test lint fmt vet run clean docs golden golden-image golden-capture vnc-live vnc-live-fake

COMPANION_BINS ?= kvmd-htpasswd kvmd-totp kvmd-override kvmd-media kvmd-vnc

all: build

build:
	go build -o $(OUT)/$(BINARY) ./cmd/kvmd
	@for name in $(COMPANION_BINS); do \
		ln -sf $(BINARY) "$(OUT)/$$name"; \
	done

gen:
	go run ./cmd/genkeymap -csv keymap.csv -keysyms keysyms.csv -unicode keysym_unicode.csv -out internal/keyboard/mappings.go -keysyms-out internal/keyboard/keysyms.go

test:
	go test ./...

vnc-live: ## live VNC acceptance against a real ustreamer/CH9329 stack
	VNC_PHASES=$(VNC_PHASES) ./scripts/vnc-acceptance.sh

vnc-live-fake: ## VNC fake/E2E checks suitable for CI
	go test ./internal/apps/vnc/...

golden: ## compare the Go daemon against the Python-captured golden files
	go test -tags golden -run TestGolden -count=1 ./internal/apps/kvmd

golden-image: ## build the Python capture container
	docker build -t $(GOLDEN_CAPTURE_IMAGE) \
		-f $(GOLDEN_DIR)/capture/Dockerfile $(GOLDEN_DIR)

golden-capture: golden-image ## re-capture the canonical files from Python kvmd
	docker run --rm \
		-v "$(abspath $(GOLDEN_KVMD_DIR)):/src:ro" \
		-v "$(abspath $(GOLDEN_DIR)):/golden" \
		-v "$(abspath $(GOLDEN_DIR))/capture/env.py:/src/kvmd/env.py:ro" \
		$(GOLDEN_CAPTURE_IMAGE)

fmt:
	gofmt -w .

vet:
	go vet ./...

lint: fmt vet

run:
	go run ./cmd/kvmd $(ARGS)

docs:
	@echo "Documentation lives in docs/*.md"

clean:
	rm -rf $(OUT)
