package redact

import (
	"strings"
	"testing"
)

func TestSecrets(t *testing.T) {
	for _, text := range []string{
		"api_key=secret-value", `"password": "secret-value 12"`, "Bearer secret-value", "https://user:secret-value@example.com", "-----BEGIN PRIVATE KEY-----\nsecret-value\n-----END PRIVATE KEY-----", "token: secret-value",
	} {
		if got := Text(text); strings.Contains(got, "secret-value") || !strings.Contains(got, "[redacted]") {
			t.Fatalf("missed %q", text)
		}
	}
	if Text("27 tokens and a cost of 3") != "27 tokens and a cost of 3" {
		t.Fatal("changed ordinary text")
	}
}
