FROM golang:1.24-alpine AS builder
RUN apk add --no-cache make

WORKDIR /build
COPY go.mod go.sum Makefile ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 make release

FROM node:22-alpine

# Install Claude Code CLI
RUN npm install -g @anthropic-ai/claude-code

# Copy binary from builder
COPY --from=builder /build/main /usr/local/bin/claude-serve

# Create non-root user
RUN adduser -D -h /home/claude claude
USER claude
WORKDIR /home/claude

# Claude credentials: mount ~/.claude or set ANTHROPIC_API_KEY
# docker run -v ~/.claude:/home/claude/.claude claude-serve

EXPOSE 11435
ENTRYPOINT ["claude-serve"]
