package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCredentialPreviewDoesNotExposeCredentials(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{"vless://private-id@example.invalid:443?token=secret", "vless://…"},
		{"https://example.invalid/sub/secret", "https://…"},
		{"unknown://secret", "••••••••"},
		{"not a URL secret", "••••••••"},
	} {
		if got := credentialPreview(tc.value); got != tc.want {
			t.Errorf("preview %q: %q", tc.want, got)
		}
	}
}

func TestTelegramResultCopyButtons(t *testing.T) {
	markup := telegramMarkup{
		Copies: []telegramCopyButton{{"Copy key", "vless://synthetic"}, {"Copy SUB", strings.Repeat("x", 257)}, {"Invalid", "a\nb"}},
		Inline: [][]telegramButton{{{"My keys", "keys"}, {"Support", "support"}}},
	}
	raw, err := json.Marshal(markup)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Keyboard [][]map[string]any `json:"inline_keyboard"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Keyboard) != 2 || len(result.Keyboard[0]) != 1 || len(result.Keyboard[1]) != 2 {
		t.Fatal("unexpected keyboard layout")
	}
	if result.Keyboard[0][0]["copy_text"] == nil || result.Keyboard[0][0]["callback_data"] != nil {
		t.Fatal("invalid copy button")
	}
}
