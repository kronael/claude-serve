package main

import (
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const usage = `jwt - JWT generator for claude-serve

Usage:
  jwt secret [-b N]              Generate secret (default 64 bytes)
  jwt token [-e DUR] [SECRET]    Generate token (default 1 year, or JWT_SECRET)
`

func main() {
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	if flag.NArg() < 1 {
		flag.Usage()
		os.Exit(1)
	}
	switch flag.Arg(0) {
	case "secret":
		secretCmd(flag.Args()[1:])
	case "token":
		tokenCmd(flag.Args()[1:])
	default:
		flag.Usage()
		os.Exit(1)
	}
}

func secretCmd(args []string) {
	fs := flag.NewFlagSet("secret", flag.ExitOnError)
	n := fs.Int("b", 64, "bytes")
	fs.Parse(args)
	b := make([]byte, *n)
	rand.Read(b)
	fmt.Println(base64.URLEncoding.EncodeToString(b))
}

func tokenCmd(args []string) {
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
