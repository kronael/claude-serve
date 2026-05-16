package claude

import "testing"

func TestExtractText(t *testing.T) {
	evt := Event{Raw: map[string]any{
		"type": "assistant",
		"message": map[string]any{
			"content": []any{
				map[string]any{"type": "thinking", "thinking": "ignored"},
				map[string]any{"type": "text", "text": "hello "},
				map[string]any{"type": "text", "text": "world"},
			},
		},
	}}
	if got := ExtractText(evt); got != "hello world" {
		t.Fatalf("ExtractText = %q, want %q", got, "hello world")
	}
}

func TestSpawnMissingModel(t *testing.T) {
	if _, err := Spawn(nil, Config{}); err == nil {
		t.Fatal("expected error for missing model")
	}
}
