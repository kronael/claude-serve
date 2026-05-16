// Real-`pi` end-to-end smoke test. Verifies that sst's pi CLI coding
// agent can use claude-serve as a model backend. Opt-in via:
//
//	CLAUDE_SERVE_SMOKE=1 go test -count=1 ./test/smoke -v -run TestPi -timeout 5m
//
// How pi is wired to claude-serve
// -------------------------------
// pi's provider registry lives in `${PI_CODING_AGENT_DIR}/models.json`
// (the default `PI_CODING_AGENT_DIR` is `~/.pi/agent`). Each provider
// entry declares `baseUrl`, `apiKey`, an `api` shape, and a list of
// models. We register a `claude-serve` provider whose `baseUrl` points
// at the in-process httpServer started by `httpServer(t)` and whose
// `api` is `openai-completions` (claude-serve speaks
// `/v1/chat/completions`). The `apiKey` is a placeholder — claude-serve
// does not check authorization.
//
// Reproducing manually:
//
//	export PI_CODING_AGENT_DIR=$(mktemp -d)
//	cat > $PI_CODING_AGENT_DIR/models.json <<EOF
//	{ "providers": { "claude-serve": {
//	    "baseUrl": "http://127.0.0.1:11435/v1",
//	    "api": "openai-completions",
//	    "apiKey": "not-needed",
//	    "models": [{ "id": "haiku", "name": "Haiku via claude-serve",
//	      "reasoning": false, "input": ["text"],
//	      "cost": {"input":0,"output":0,"cacheRead":0,"cacheWrite":0},
//	      "contextWindow": 200000, "maxTokens": 8192 }] } } }
//	EOF
//	echo '{"lastChangelogVersion":"0.51.6"}' > $PI_CODING_AGENT_DIR/settings.json
//	claude-serve --http=:11435 &
//	pi --provider claude-serve --model haiku --no-tools -p "Reply with exactly: marker_pi_xyz"
package smoke

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPiAgentRoundTrip starts claude-serve on a random port, runs pi
// with our endpoint as its provider, asks for a deterministic marker,
// and asserts that marker appears in pi's stdout. Verifies the full
// chain: pi -> OpenAI-shape HTTP -> claude-serve -> claude CLI ->
// Anthropic API -> response back through every layer.
func TestPiAgentRoundTrip(t *testing.T) {
	requireSmoke(t)
	piPath, err := exec.LookPath("pi")
	if err != nil {
		// Fall back to the bun-installed default location so smoke tests
		// run on dev machines without pi on PATH.
		const fallback = "/home/onvos/.bun/bin/pi"
		if _, statErr := os.Stat(fallback); statErr == nil {
			piPath = fallback
		} else {
			t.Skip("pi CLI not installed")
		}
	}

	base, stop := httpServer(t)
	defer stop()

	// Isolate pi config so we don't touch the user's ~/.pi/agent.
	piDir := t.TempDir()

	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	const marker = "marker_pi_xyz"
	const providerName = "claude-serve"

	modelsJSON := `{
  "providers": {
    "` + providerName + `": {
      "baseUrl": "http://` + u.Host + `/v1",
      "api": "openai-completions",
      "apiKey": "not-needed",
      "models": [{
        "id": "haiku",
        "name": "Haiku via claude-serve",
        "reasoning": false,
        "input": ["text"],
        "cost": {"input":0,"output":0,"cacheRead":0,"cacheWrite":0},
        "contextWindow": 200000,
        "maxTokens": 8192
      }]
    }
  }
}
`
	if err := os.WriteFile(filepath.Join(piDir, "models.json"), []byte(modelsJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(piDir, "settings.json"), []byte(`{"lastChangelogVersion":"0.51.6"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	prompt := "Reply with exactly this token and nothing else: " + marker
	cmd := exec.CommandContext(ctx, piPath,
		"--provider", providerName,
		"--model", "haiku",
		"--no-tools",
		"--no-extensions",
		"--no-skills",
		"--no-prompt-templates",
		"--no-themes",
		"--no-session",
		"--mode", "text",
		"-p", prompt,
	)
	// Run pi from a clean tempdir (pi probes cwd for project files).
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"PI_CODING_AGENT_DIR="+piDir,
		// Belt-and-braces: kill any inherited provider creds so pi
		// can't silently fall back to another backend.
		"ANTHROPIC_API_KEY=",
		"OPENAI_API_KEY=",
		"GEMINI_API_KEY=",
	)
	cmd.Stdin = nil

	out, runErr := cmd.CombinedOutput()
	t.Logf("pi exit err=%v\n--- pi output ---\n%s\n--- end ---", runErr, out)
	if runErr != nil {
		t.Fatalf("pi failed: %v\noutput:\n%s", runErr, out)
	}

	// pi --mode text prints the assistant's final text response to
	// stdout. Anything else means the round-trip silently broke.
	if !strings.Contains(strings.ToLower(string(out)), marker) {
		t.Fatalf("pi output did not contain marker %q; got:\n%s", marker, out)
	}
}
