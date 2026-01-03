.PHONY: build release test smoke lint clean run fmt deps

build:
	go build -o ./tmp/main .
	go build -o ./tmp/jwt ./cmd/jwt

release:
	go build -ldflags="-s -w" -o ./tmp/main .
	go build -ldflags="-s -w" -o ./tmp/jwt ./cmd/jwt

test:
	go test -short -v ./...

smoke:
	go test -v ./...

lint:
	go vet ./...
	@command -v staticcheck >/dev/null && staticcheck ./... || true

clean:
	rm -rf ./tmp/*
	rm -rf ./log/*

run: build
	./tmp/main

fmt:
	go fmt ./...

deps:
	go mod download
	go mod tidy

all: build
