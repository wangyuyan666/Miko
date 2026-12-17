.PHONY: build install test clean

BINARY := miko
INSTALL_DIR := /usr/local/bin
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/wangyuyan666/Miko/internal/cli.Version=$(VERSION)

build:
	go build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/miko

install: build
	install -m 755 $(BINARY) $(INSTALL_DIR)/$(BINARY)

test:
	go test -v ./...

clean:
	rm -f $(BINARY)
