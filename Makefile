BINARY ?= kvmd
OUT    ?= bin
ARGS   ?=
VNC_PHASES ?= base,auth,input,fallback,http,h264
VNC_ADDR   ?= 127.0.0.1:5900
VNC_PASS   ?= secret
VNC_USER   ?= admin
KVMD_PASS  ?= secret

COMPOSE           ?= docker compose -f deploy/compose.yaml
COMPOSE_ENV_FILE  ?= deploy/.env
DOCKER_PLATFORMS  ?= linux/amd64,linux/arm64
BUILDX_BUILDER    ?= pikvmgo-builder

GOLDEN_DIR           ?= internal/apps/kvmd/testdata/golden
GOLDEN_CAPTURE_IMAGE ?= pikvmgo-golden-capture
GOLDEN_KVMD_DIR      ?= ../kvmd

.PHONY: all build gen test lint fmt vet run clean docs golden golden-image golden-capture vnc-live vnc-live-fake \
	vnc-live-container h264-live docker-config docker-build docker-buildx docker-up docker-down docker-logs docker-ps docker-restart

COMPANION_BINS ?= kvmd-htpasswd kvmd-totp kvmd-override kvmd-media kvmd-vnc kvmd-helper-swapfiles kvmd-edidconf kvmd-nginx-mkconf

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

vnc-live-container: ## live VNC checks against an already running container
	PIKVMGO_VNC_LIVE=1 \
	PIKVMGO_LIVE_VNC_ADDR="$(VNC_ADDR)" \
	PIKVMGO_LIVE_AUTH=vncauth \
	PIKVMGO_LIVE_USER="$(VNC_USER)" \
	PIKVMGO_LIVE_PASS="$(KVMD_PASS)" \
	PIKVMGO_LIVE_VNCAUTH_PASS="$(VNC_PASS)" \
	go test -tags live -count=1 \
		-run 'TestLive(VideoTight|VideoJPEG|Auth|UI|NoResize|RejectWithoutJPEG|SetEncodingsTimeout|Lifecycle)$$' \
		./internal/apps/vnc

h264-live: ## live H.264 WebCodecs/VNC acceptance against a VAAPI Docker host
	bash scripts/h264-acceptance.sh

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

docker-config: ## validate the Compose file without requiring deploy/.env
	KVMD_PASSWORD=config-check VNC_PASSWORD=config-check $(COMPOSE) config --quiet

docker-build: ## build both service images
	KVMD_PASSWORD=compose VNC_PASSWORD=compose $(COMPOSE) build

docker-buildx: ## build backend and web for linux/amd64 + linux/arm64 (cache only)
	@docker buildx inspect "$(BUILDX_BUILDER)" >/dev/null 2>&1 || \
		docker buildx create --name "$(BUILDX_BUILDER)" --driver docker-container >/dev/null
	docker buildx build --builder "$(BUILDX_BUILDER)" --platform $(DOCKER_PLATFORMS) --output=type=cacheonly \
		-f deploy/docker/backend.Dockerfile -t pikvmgo-backend:multiarch .
	docker buildx build --builder "$(BUILDX_BUILDER)" --platform $(DOCKER_PLATFORMS) --output=type=cacheonly \
		-f deploy/docker/web.Dockerfile -t pikvmgo-web:multiarch .

docker-up: ## start the stack and wait for readiness
	@test -f "$(COMPOSE_ENV_FILE)" || { \
		echo "$(COMPOSE_ENV_FILE) is missing; copy deploy/.env.example and set the passwords" >&2; \
		exit 1; \
	}
	$(COMPOSE) --env-file "$(COMPOSE_ENV_FILE)" up -d --build --wait

docker-down: ## stop the stack (named volumes are preserved)
	$(COMPOSE) --env-file "$(COMPOSE_ENV_FILE)" down

docker-logs: ## follow logs from both services
	$(COMPOSE) --env-file "$(COMPOSE_ENV_FILE)" logs -f --tail=200

docker-ps: ## show service and health status
	$(COMPOSE) --env-file "$(COMPOSE_ENV_FILE)" ps

docker-restart: ## restart the backend service
	$(COMPOSE) --env-file "$(COMPOSE_ENV_FILE)" restart pikvm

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
