.PHONY: build release test smoke lint clean run fmt deps

build:
	go build -o ./tmp/main .

release:
	go build -ldflags="-s -w" -o ./tmp/main .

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
