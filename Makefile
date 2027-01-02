SHELL := /bin/bash
BIN := bin/rnd
VERSION ?= 0.4.0
GOOS ?= $(shell go env GOOS)
LDFLAGS := -s -w -X github.com/kdsmith18542/rnd/internal/version.Version=$(VERSION)

.PHONY: build build-ui build-go build-dev test cover vet fmt clean install

## build: production binary for the host OS with the web UI embedded (bin/rnd)
build: build-ui build-go

## build-ui: install frontend deps and build the bundle into internal/webui/dist
build-ui:
	cd web && npm ci --no-audit --no-fund
	cd web && npm run build

## build-go: static host-OS binary with the embedded UI (requires build-ui first)
build-go:
	CGO_ENABLED=0 GOOS=$(GOOS) go build -tags release -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/rnd

## build-dev: smaller build for CLI/API work; serves a placeholder page instead of the UI
build-dev:
	CGO_ENABLED=0 GOOS=$(GOOS) go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/rnd

test:
	go test ./...

## cover: run tests with coverage and print the per-package and total summary
cover:
	go test -covermode=atomic -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out

vet:
	go vet ./...

fmt:
	gofmt -w ./cmd ./internal

clean:
	rm -rf bin internal/webui/dist

## install: build and copy the binary to ~/.local/bin/rnd
install: build
	install -Dm755 $(BIN) $(HOME)/.local/bin/rnd
