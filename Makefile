VERSION ?= 0.1.0
BIN := bin/drain-proof

.PHONY: build test fmt vet

build:
	mkdir -p bin
	go build -trimpath -ldflags "-s -w" -o $(BIN) ./cmd/drain-proof

test:
	go test ./...

fmt:
	gofmt -w cmd internal

vet:
	go vet ./...
