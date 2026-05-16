.PHONY: build test smoke run lint vet tidy clean

BIN := tmp/claude-serve
PORT ?= 11435

build:
	mkdir -p tmp
	go build -o $(BIN) ./cmd/claude-serve

test:
	go test -count=1 -timeout 30s ./internal/...

smoke:
	CLAUDE_SERVE_SMOKE=1 go test -race -count=1 -timeout 5m -v ./test/smoke

run: build
	./$(BIN) --http=:$(PORT)

vet:
	go vet ./...

lint: vet
	gofmt -l . | tee /tmp/gofmt.diff
	test ! -s /tmp/gofmt.diff

tidy:
	go mod tidy

clean:
	rm -rf tmp dist
