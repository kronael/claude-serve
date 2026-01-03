.PHONY: build release install test smoke lint clean run fmt deps image

build:
	go build -o ./tmp/main .
	go build -o ./tmp/jwt ./cmd/jwt

release:
	go build -ldflags="-s -w" -o main .
	go build -ldflags="-s -w" -o jwt ./cmd/jwt

install: release
	install -m 755 main $(DESTDIR)/usr/local/bin/claude-serve
	install -m 755 jwt $(DESTDIR)/usr/local/bin/claude-serve-jwt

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

image:
	docker build -t claude-serve .

all: build
