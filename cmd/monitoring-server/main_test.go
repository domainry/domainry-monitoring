package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	monitoringapplication "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

type controlAlertReaderStub struct{}

func (controlAlertReaderStub) Active(context.Context) ([]monitoringapplication.AlertView, error) {
	return []monitoringapplication.AlertView{}, nil
}

func TestOpenControlServiceRequiresPairedEndpointAndVerificationKey(t *testing.T) {
	t.Setenv("MONITOR_CONTROL_ORIGIN", "http://127.0.0.1:8080")
	t.Setenv("MONITOR_CONTROL_VERIFICATION_KEY_FILE", "")
	if _, err := openControlService(controlAlertReaderStub{}); err == nil {
		t.Fatal("control endpoint without proof key accepted")
	}

	keyPath := filepath.Join(t.TempDir(), "control-proof-key")
	if err := os.WriteFile(keyPath, []byte(strings.Repeat("k", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MONITOR_CONTROL_VERIFICATION_KEY_FILE", keyPath)
	service, err := openControlService(controlAlertReaderStub{})
	if err != nil || service == nil {
		t.Fatalf("service=%v err=%v", service, err)
	}
}

func TestReadControlVerificationKeyBoundsInputWithoutLeakingSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "oversized-secret-value")
	if err := os.WriteFile(path, []byte(strings.Repeat("s", 4097)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := readControlVerificationKey(path)
	if err == nil || strings.Contains(err.Error(), "ssss") || strings.Contains(err.Error(), path) {
		t.Fatalf("err=%v", err)
	}
}
