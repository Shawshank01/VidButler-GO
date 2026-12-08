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
	if !strings.Contains(output.String(), "https://example.test/v1") || RedactSecrets("prefix token", "token") != "prefix ***" {
		t.Fatal("log lost diagnostic context or explicit redaction failed")
	}
}
