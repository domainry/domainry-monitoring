package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

type operatorTraceReaderStub struct{}

func (operatorTraceReaderStub) Search(context.Context, monitoringapplication.TraceSearch) (monitoringapplication.TraceSearchResult, error) {
	return monitoringapplication.TraceSearchResult{}, nil
}

func (operatorTraceReaderStub) Trace(context.Context, string, time.Time, time.Time) (monitoringapplication.ExecutionTrace, error) {
	return monitoringapplication.ExecutionTrace{}, nil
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

func TestOpenOperatorServiceRequiresOneAbsoluteSQLitePath(t *testing.T) {
	t.Setenv("MONITOR_DATABASE_PATH", "")
	if _, _, _, err := openOperatorServices(t.Context(), controlAlertReaderStub{}, maintenanceSilencerStub{}, operatorTraceReaderStub{}); err == nil {
		t.Fatal("missing database path accepted")
	}
	databasePath := filepath.Join(t.TempDir(), "monitor.db")
	t.Setenv("MONITOR_DATABASE_PATH", databasePath)
	service, curation, database, err := openOperatorServices(t.Context(), controlAlertReaderStub{}, maintenanceSilencerStub{}, operatorTraceReaderStub{})
	if err != nil || service == nil || curation == nil || database == nil {
		t.Fatalf("service=%v curation=%v database=%v err=%v", service, curation, database, err)
	}
	defer database.Close()
	var count int
	if err = database.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name LIKE '_monitor_%'`).Scan(&count); err != nil || count != 5 {
		t.Fatalf("table count=%d err=%v", count, err)
	}
	if err = database.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='_schema_migrations'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("migration ledger count=%d err=%v", count, err)
	}
	info, err := os.Stat(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%v", info.Mode().Perm())
	}
}

func TestOpenDiagnosisInferenceProviderRequiresCompleteSecretBackedConfiguration(t *testing.T) {
	for _, key := range []string{"MONITOR_AI_DIAGNOSIS_ENDPOINT", "MONITOR_AI_DIAGNOSIS_MODEL", "MONITOR_AI_DIAGNOSIS_API_KEY_FILE"} {
		t.Setenv(key, "")
	}
	provider, err := openDiagnosisInferenceProvider()
	if err != nil || provider != nil {
		t.Fatalf("provider=%v err=%v", provider, err)
	}
	t.Setenv("MONITOR_AI_DIAGNOSIS_ENDPOINT", "https://inference.example.invalid/v1/chat/completions")
	if _, err = openDiagnosisInferenceProvider(); err == nil {
		t.Fatal("partial AI diagnosis configuration accepted")
	}
	credentialPath := filepath.Join(t.TempDir(), "ai-credential")
	if err = os.WriteFile(credentialPath, []byte("secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MONITOR_AI_DIAGNOSIS_MODEL", "model-safe")
	t.Setenv("MONITOR_AI_DIAGNOSIS_API_KEY_FILE", credentialPath)
	provider, err = openDiagnosisInferenceProvider()
	if err != nil || provider == nil || provider.Model() != "model-safe" {
		t.Fatalf("provider=%v err=%v", provider, err)
	}
}

func TestReadDiagnosisCredentialBoundsInputWithoutLeakingSecretOrPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private-ai-secret")
	if err := os.WriteFile(path, []byte(strings.Repeat("s", 4097)), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := readDiagnosisCredential(path)
	if err == nil || strings.Contains(err.Error(), "ssss") || strings.Contains(err.Error(), path) {
		t.Fatalf("err=%v", err)
	}
}
