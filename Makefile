BINARY ?= kvmd
OUT    ?= bin
ARGS   ?=

.PHONY: all build gen test lint fmt vet run clean docs

all: build

build:
	go build -o $(OUT)/$(BINARY) ./cmd/kvmd

gen:
	go run ./cmd/genkeymap -csv keymap.csv -out internal/keyboard/mappings.go

test:
	go test ./...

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
