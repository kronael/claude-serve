FROM golang:1.23-alpine AS builder

WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY cmd/ cmd/
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o claude-serve .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o jwt ./cmd/jwt

FROM alpine:3.20

RUN apk add --no-cache ca-certificates
COPY --from=builder /build/claude-serve /usr/local/bin/
COPY --from=builder /build/jwt /usr/local/bin/

EXPOSE 11435
ENTRYPOINT ["claude-serve"]
