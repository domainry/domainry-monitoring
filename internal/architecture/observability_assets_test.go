package architecture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMonitorOwnsRuntimeDashboardRulesAndRunbooks(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	dashboardPath := filepath.Join(root, "deploy/private-local/observability/grafana/provisioning/dashboards/json/runtime-overview.json")
	raw, err := os.ReadFile(dashboardPath)
	if err != nil {
		t.Fatal(err)
	}
	var dashboard map[string]any
	if err = json.Unmarshal(raw, &dashboard); err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(string(raw))
	for _, forbidden := range []string{"workspace_id", "user_id", "record_id", "raw_path", "url=", "endpoint=", "table=", "table_name"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("Runtime dashboard contains unbounded dimension %q", forbidden)
		}
	}
	for _, required := range []string{"http_requests_total", "db_query_duration_seconds", "worker_owner_queue_depth", "worker_owner_queue_lag_seconds", "worker_owner_outcomes_total", "connector_request_duration_seconds", "telemetry_dropped_series_total"} {
		if !strings.Contains(text, required) {
			t.Fatalf("Runtime dashboard is missing required signal %q", required)
		}
	}

	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/runtime-slo-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	ruleText := string(rules)
	if strings.Contains(ruleText, "conf/observability") {
		t.Fatal("Monitor rule set still links to Plane-owned observability assets")
	}
	for _, section := range []string{"http-error-budget-burn", "migration-blocked", "telemetry-cardinality-drop", "database-pool-saturation", "worker-retry-and-dead-letter", "backup-and-restore-evidence"} {
		if !strings.Contains(ruleText, "docs/runbooks/runtime-slo.md#"+section) {
			t.Fatalf("Runtime SLO rules are missing runbook section %q", section)
		}
	}
}

func TestPrometheusScrapesMonitorThroughItsInternalOpsListener(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	target, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/targets/domainry.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(target), `"domainry-monitoring-server:8093"`) || strings.Contains(string(target), `"domainry-monitoring-server:8090"`) {
		t.Fatalf("Monitor target must use only the internal ops listener: %s", target)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), `MONITOR_OPS_ADDR: ":8093"`) {
		t.Fatal("Monitor Compose does not configure the fixed internal ops listener")
	}
}
