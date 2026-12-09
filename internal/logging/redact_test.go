package logging

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRedactedLogging(t *testing.T) {
	var output bytes.Buffer
	New(&output).Warn("Authorization: Bearer demo-token",
		"error", errors.New("request https://user:my-password@example.test/v1?key=private-value#fragment"),
		"apiKey", "separate-key")
	for _, value := range []string{"demo-token", "my-password", "private-value", "fragment", "separate-key"} {
		if strings.Contains(output.String(), value) {
			t.Fatal("log contained secret material")
		}
	}
	if !strings.Contains(output.String(), "https://example.test/v1") {
		t.Fatal("log lost diagnostic context")
	}
}

func TestRedactSecretsMinimumLength(t *testing.T) {
	const text = "The token remains. 你好. token1-long and token1. Bearer he."
	const want = "The token remains. 你好. *** and ***. Bearer ***"
	if got := RedactSecrets(text, "token1", "token1-long", "a", "he", "你好", "token"); got != want {
		t.Fatalf("redacted text = %q, want %q", got, want)
	}
}
