PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/camggould/tailwind/internal/cli.Version=$(VERSION)

.PHONY: build install test clean

build:
	@mkdir -p bin
	go build -ldflags "$(LDFLAGS)" -o bin/tailwind ./cmd/tailwind

install: build
	@mkdir -p $(BINDIR)
	install -m 0755 bin/tailwind $(BINDIR)/tailwind
	@echo "Installed tailwind to $(BINDIR)/tailwind"

test:
	go test -v -race ./...

clean:
	rm -rf bin coverage.out
