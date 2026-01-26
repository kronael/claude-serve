package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/joho/godotenv"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "jwt" {
		jwtCmd(os.Args[2:])
		return
	}

	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		log.Printf("dotenv: %v", err)
	}

	cfg := LoadConfigFromEnv()

	claude := NewClaudeRunner(cfg)
	server := NewServer(cfg, claude)

	srv := &http.Server{
		Addr:         server.Addr(),
		Handler:      server,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: cfg.Timeout,
	}

	go func() {
		log.Printf("listening on %s", srv.Addr)
		if err := srv.ListenAndServe(); err != http.ErrServerClosed {
			log.Fatalf("server: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	log.Println("shutting down...")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}

const jwtUsage = `Usage:
  claude-serve jwt secret [-b N]           Generate secret (default 64 bytes)
  claude-serve jwt token [-e DUR] [SECRET] Generate token (default 1 year)
`

func jwtCmd(args []string) {
	if len(args) < 1 {
		fmt.Fprint(os.Stderr, jwtUsage)
		os.Exit(1)
	}
	switch args[0] {
	case "secret":
		jwtSecretCmd(args[1:])
	case "token":
		jwtTokenCmd(args[1:])
	default:
		fmt.Fprint(os.Stderr, jwtUsage)
		os.Exit(1)
	}
}

func jwtSecretCmd(args []string) {
	fs := flag.NewFlagSet("secret", flag.ExitOnError)
	n := fs.Int("b", 64, "bytes")
	fs.Parse(args)
	b := make([]byte, *n)
	if _, err := rand.Read(b); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(base64.URLEncoding.EncodeToString(b))
}

func jwtTokenCmd(args []string) {
	fs := flag.NewFlagSet("token", flag.ExitOnError)
	exp := fs.Duration("e", 24*365*time.Hour, "expiry")
	fs.Parse(args)

	secret := os.Getenv("JWT_SECRET")
	if fs.NArg() > 0 {
		secret = fs.Arg(0)
	}
	if secret == "" {
		fmt.Fprintln(os.Stderr, "error: secret required")
		os.Exit(1)
	}

	claims := jwt.RegisteredClaims{
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(*exp)),
		IssuedAt:  jwt.NewNumericDate(time.Now()),
	}
	tok, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(secret))
	fmt.Println(tok)
}
