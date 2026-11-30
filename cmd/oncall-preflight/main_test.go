package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateAcceptsDistinctHTTPSWebhookSecrets(t *testing.T) {
	directory := t.TempDir()
	primary := writeSecret(t, directory, "primary", "https://primary.example.invalid/oncall/token\n")
	fallback := writeSecret(t, directory, "fallback", "https://fallback.example.invalid/oncall/token\n")
	if err := validate(primary, fallback); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRejectsSharedFailureDomainEndpoint(t *testing.T) {
	directory := t.TempDir()
	primary := writeSecret(t, directory, "primary", "https://oncall.example.invalid/primary-account")
	fallback := writeSecret(t, directory, "fallback", "https://ONCALL.example.invalid/fallback-account")
	if err := validate(primary, fallback); err == nil || !strings.Contains(err.Error(), "different hosts") {
		t.Fatalf("err=%v", err)
	}
}

func TestReadWebhookURLRejectsInsecureOrEmbeddedCredentials(t *testing.T) {
	directory := t.TempDir()
	for name, value := range map[string]string{
		"http":        "http://primary.example.invalid/oncall",
		"userinfo":    "https://user:secret@primary.example.invalid/oncall",
		"fragment":    "https://primary.example.invalid/oncall#secret",
		"not_a_url":   "://missing",
		"empty_value": "   \n",
	} {
		t.Run(name, func(t *testing.T) {
			path := writeSecret(t, directory, name, value)
			if _, err := readWebhookURL(name, path); err == nil {
				t.Fatal("invalid webhook URL accepted")
			}
		})
	}
}

func writeSecret(t *testing.T, directory, name, value string) string {
	t.Helper()
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
