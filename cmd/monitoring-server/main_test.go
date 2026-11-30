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

type maintenanceSilencerStub struct{}

func (maintenanceSilencerStub) Ensure(context.Context, monitoringapplication.MaintenanceWindow) (string, error) {
	return "silence-1", nil
}

func (maintenanceSilencerStub) Delete(context.Context, string) error { return nil }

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

func TestOpenOperatorServiceRequiresOneAbsoluteSQLitePath(t *testing.T) {
	t.Setenv("MONITOR_DATABASE_PATH", "")
	if _, _, err := openOperatorService(t.Context(), controlAlertReaderStub{}, maintenanceSilencerStub{}); err == nil {
		t.Fatal("missing database path accepted")
	}
	databasePath := filepath.Join(t.TempDir(), "monitor.db")
	t.Setenv("MONITOR_DATABASE_PATH", databasePath)
	service, database, err := openOperatorService(t.Context(), controlAlertReaderStub{}, maintenanceSilencerStub{})
	if err != nil || service == nil || database == nil {
		t.Fatalf("service=%v database=%v err=%v", service, database, err)
	}
	defer database.Close()
	var count int
	if err = database.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name LIKE '_monitor_%'`).Scan(&count); err != nil || count != 3 {
		t.Fatalf("table count=%d err=%v", count, err)
	}
	info, err := os.Stat(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%v", info.Mode().Perm())
	}
}
