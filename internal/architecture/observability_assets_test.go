package architecture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOnCallRoutingUsesDistinctSecretBackedPrimaryAndFallback(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	config, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/alertmanager/alertmanager.oncall.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(config)
	for _, required := range []string{
		"receiver: oncall-primary",
		"receiver: oncall-fallback",
		`alertname="DomainryAlertDeliveryFailed"`,
		"url_file: /run/secrets/domainry_oncall_primary_url",
		"url_file: /run/secrets/domainry_oncall_fallback_url",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("on-call Alertmanager config is missing %q", required)
		}
	}
	if strings.Count(text, "send_resolved: true") != 2 {
		t.Fatal("both primary and fallback receivers must deliver resolved notifications")
	}
	if strings.Contains(text, "url: http") || strings.Contains(text, "url: https") {
		t.Fatal("on-call webhook URLs must come from mounted secret files")
	}

	overlay, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.oncall.yml"))
	if err != nil {
		t.Fatal(err)
	}
	overlayText := string(overlay)
	for _, required := range []string{
		"ALERTMANAGER_PRIMARY_WEBHOOK_URL_FILE:?",
		"ALERTMANAGER_FALLBACK_WEBHOOK_URL_FILE:?",
		"/app/domainry-oncall-preflight",
		"network_mode: none",
		"condition: service_completed_successfully",
	} {
		if !strings.Contains(overlayText, required) {
			t.Fatalf("on-call Compose overlay is missing %q", required)
		}
	}

	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rules), "alert: DomainryAlertDeliveryFailed") || !strings.Contains(string(rules), "alertmanager_notifications_failed_total") {
		t.Fatal("primary delivery failure does not produce the alert routed to the independent fallback")
	}
}

func TestCollectorSelfMonitoringUsesThePinnedWireMetricContract(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	collector, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/otel-collector/collector.yml"))
	if err != nil {
		t.Fatal(err)
	}
	collectorText := string(collector)
	for _, required := range []string{"without_type_suffix: true", "OTEL_EXPORTER_QUEUE_SIZE:-4096"} {
		if !strings.Contains(collectorText, required) {
			t.Fatalf("Collector metric/fault contract is missing %q", required)
		}
	}
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	ruleText := string(rules)
	for _, required := range []string{
		"DomainryCollectorExportQueueSaturated", "otelcol_exporter_queue_size", "otelcol_exporter_queue_capacity",
		"otelcol_exporter_enqueue_failed_spans", "otelcol_exporter_send_failed_spans",
		"otelcol_receiver_refused_spans", "otelcol_receiver_failed_spans",
	} {
		if !strings.Contains(ruleText, required) {
			t.Fatalf("Collector self-monitoring rules are missing real wire metric %q", required)
		}
	}
	for _, forbidden := range []string{"otelcol_exporter_send_failed_spans_total", "otelcol_processor_refused_spans_total"} {
		if strings.Contains(ruleText, forbidden) {
			t.Fatalf("Collector self-monitoring rules use nonexistent metric %q", forbidden)
		}
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), "OTEL_EXPORTER_QUEUE_SIZE: ${OTEL_EXPORTER_QUEUE_SIZE:-4096}") {
		t.Fatal("Collector queue fault override is not bounded to the default 4096 capacity")
	}
}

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
	if !strings.Contains(string(target), `"host.docker.internal:8083"`) || !strings.Contains(string(target), `"service_name": "domainry-runtime"`) {
		t.Fatalf("Runtime target must use the one fixed local ops listener: %s", target)
	}
	if !strings.Contains(string(target), `"host.docker.internal:8283"`) || !strings.Contains(string(target), `"service_name": "domainry-plane"`) {
		t.Fatalf("Plane target must use the one fixed local listener: %s", target)
	}
	if !strings.Contains(string(target), `"host.docker.internal:8092"`) || !strings.Contains(string(target), `"service_name": "domainry-im"`) {
		t.Fatalf("IM target must use the one fixed standalone listener: %s", target)
	}
	standalone, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/targets/standalone.json"))
	if err != nil {
		t.Fatal(err)
	}
	var standaloneGroups []struct {
		Targets []string          `json:"targets"`
		Labels  map[string]string `json:"labels"`
	}
	if err := json.Unmarshal(standalone, &standaloneGroups); err != nil {
		t.Fatalf("decode standalone target catalog: %v", err)
	}
	wantOwners := []string{"identity", "agent", "integration", "knowledge", "scheduler", "notification", "delivery"}
	if len(standaloneGroups) != len(wantOwners) {
		t.Fatalf("standalone target count=%d want=%d", len(standaloneGroups), len(wantOwners))
	}
	for index, owner := range wantOwners {
		labels := standaloneGroups[index].Labels
		if len(standaloneGroups[index].Targets) != 1 || labels["owner"] != owner || labels["service_name"] == "" || labels["topology"] != "standalone" || labels["target_required"] != "optional" {
			t.Fatalf("standalone target[%d]=%#v", index, standaloneGroups[index])
		}
	}
	if standaloneGroups[0].Targets[0] != "host.docker.internal:8094" || standaloneGroups[0].Labels["service_name"] != "domainry-identity" {
		t.Fatalf("Identity target must use its one fixed host listener: %#v", standaloneGroups[0])
	}
	if standaloneGroups[1].Targets[0] != "host.docker.internal:8095" || standaloneGroups[1].Labels["service_name"] != "domainry-agent" {
		t.Fatalf("Agent target must use its one fixed host listener: %#v", standaloneGroups[1])
	}
	if standaloneGroups[3].Targets[0] != "host.docker.internal:8093" || standaloneGroups[3].Labels["service_name"] != "domainry-knowledge-saas" {
		t.Fatalf("Knowledge headless target must use its one fixed host listener: %#v", standaloneGroups[3])
	}
	if standaloneGroups[4].Targets[0] != "host.docker.internal:8097" || standaloneGroups[4].Labels["service_name"] != "domainry-scheduler" {
		t.Fatalf("Scheduler target must use its one fixed host listener: %#v", standaloneGroups[4])
	}
	if standaloneGroups[2].Targets[0] != "host.docker.internal:8096" || standaloneGroups[2].Labels["service_name"] != "domainry-integration" {
		t.Fatalf("Integration target must use its one fixed host listener: %#v", standaloneGroups[2])
	}
	if standaloneGroups[5].Targets[0] != "host.docker.internal:8098" || standaloneGroups[5].Labels["service_name"] != "domainry-notification" {
		t.Fatalf("Notification target must use its one fixed host listener: %#v", standaloneGroups[5])
	}
	if standaloneGroups[6].Targets[0] != "host.docker.internal:8099" || standaloneGroups[6].Labels["service_name"] != "domainry-delivery" {
		t.Fatalf("Delivery target must use its one fixed host listener: %#v", standaloneGroups[6])
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "refresh_interval: 30s") || !strings.Contains(string(prometheus), "/etc/prometheus/targets/*.json") {
		t.Fatal("Prometheus file-SD target discovery is not configured for periodic refresh")
	}
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rules), `target_required!="optional"`) {
		t.Fatal("target-down alert pages for optional standalone targets")
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), `MONITOR_OPS_ADDR: ":8093"`) {
		t.Fatal("Monitor Compose does not configure the fixed internal ops listener")
	}
	if !strings.Contains(string(compose), `DOMAINRY_MONITORING_PROJECT: domainry-monitoring-local`) {
		t.Fatal("Alloy does not receive the fixed Monitor project identity")
	}
	for _, fixedPort := range []string{`:8090:8090`, `:3300:3000`, `:9091:9090`, `:9094:9093`, `:12346:12345`, `:4318:4318`} {
		if !strings.Contains(string(compose), fixedPort) {
			t.Fatalf("Monitor Compose is missing the fixed conflict-free host mapping %q", fixedPort)
		}
	}
	for _, conflictingPort := range []string{`:3000:3000`, `:9090:9090`, `:9093:9093`, `:12345:12345`} {
		if strings.Contains(string(compose), conflictingPort) {
			t.Fatalf("Monitor Compose reuses a host port reserved by the existing local observability stack: %q", conflictingPort)
		}
	}
	if !strings.Contains(string(compose), `"host.docker.internal:host-gateway"`) {
		t.Fatal("Prometheus cannot reach the fixed host Plane listener")
	}
	alloy, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/alloy/config.alloy"))
	if err != nil {
		t.Fatal(err)
	}
	alloyText := string(alloy)
	for _, required := range []string{
		`discovery.docker "domainry"`, `sys.env("DOMAINRY_BUSINESS_PROJECT")`,
		`discovery.docker "monitoring"`, `sys.env("DOMAINRY_MONITORING_PROJECT")`,
		`com.docker.compose.service=domainry-monitoring-server`, `loki.source.docker "monitoring"`,
		`loki.source.file "host_runtime"`, `/var/log/domainry-host/**/*.log`,
		`sys.env("DOMAINRY_HOST_LOG_SERVICE_NAME")`, `tail_from_end = true`, `loki.relabel "host_runtime"`,
		`regex  = "filename"`, `action = "labeldrop"`,
		`gitleaks_config    = "/etc/alloy/gitleaks.toml"`, `redact_with        = "[REDACTED]"`,
	} {
		if !strings.Contains(alloyText, required) {
			t.Fatalf("Alloy Docker discovery is missing %q", required)
		}
	}
	gitleaks, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/alloy/gitleaks.toml"))
	if err != nil {
		t.Fatal(err)
	}
	gitleaksText := strings.ToLower(string(gitleaks))
	for _, required := range []string{"usedefault = true", "secretgroup = 2", "authorization", "cookie", "credential", "password", "secret", "token"} {
		if !strings.Contains(gitleaksText, required) {
			t.Fatalf("Alloy secret policy is missing %q", required)
		}
	}
	if !strings.Contains(string(compose), `./alloy/gitleaks.toml:/etc/alloy/gitleaks.toml:ro`) {
		t.Fatal("Alloy custom Gitleaks policy is not mounted read-only")
	}
	if !strings.Contains(string(compose), `${DOMAINRY_HOST_LOG_DIRECTORY:-./alloy/host-logs}:/var/log/domainry-host:ro`) ||
		!strings.Contains(string(compose), `DOMAINRY_HOST_LOG_SERVICE_NAME: ${DOMAINRY_HOST_LOG_SERVICE_NAME:-domainry-runtime}`) {
		t.Fatal("Alloy host Runtime log source is not bounded by an explicit read-only directory and stable service label")
	}
}

func TestMonitorOwnsAgentAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/agent-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryAgentWorkspaceQueueCritical", "DomainryAgentWorkerSlotsExhausted", "DomainryAgentModelBudgetCritical",
		"DomainryAgentTaskQueueStalled", "DomainryAgentTaskCompletionSLOBreached", "DomainryAgentModelUnavailable",
		"docs/runbooks/agent-capacity.md#workspace-admission", "docs/runbooks/agent-capacity.md#task-queue",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Agent alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "conversation_id", "run_id", "task_id"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Agent alert rules contain high-cardinality label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/agent-rules.yml") || !strings.Contains(string(compose), "./prometheus/agent-rules.yml:/etc/prometheus/agent-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Agent rules")
	}
}

func TestMonitorOwnsIntegrationAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/integration-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryIntegrationGlobalRateCritical", "DomainryIntegrationProviderQuotaUnknown", "DomainryIntegrationWorkerSlotsExhausted",
		"DomainryIntegrationProviderRunQueueStalled", "DomainryIntegrationProviderDegraded", "DomainryIntegrationProviderDeliverySLOBreached",
		"docs/runbooks/integration-provider.md#global-rate-admission", "docs/runbooks/integration-provider.md#provider-run-queue",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Integration alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "connection_id", "invocation_id", "run_id"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Integration alert rules contain high-cardinality label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/integration-rules.yml") || !strings.Contains(string(compose), "./prometheus/integration-rules.yml:/etc/prometheus/integration-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Integration rules")
	}
}

func TestMonitorOwnsKnowledgeAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/knowledge-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryKnowledgeWorkerSlotsExhausted", "DomainryKnowledgeObjectStorageCritical", "DomainryKnowledgeCapacityUnknown",
		"DomainryKnowledgeIngestQueueNotConverging", "DomainryKnowledgeIndexQueueNotConverging", "DomainryKnowledgeProviderDependencyDegraded",
		"DomainryKnowledgeIndexCompletionSLOBreached", "DomainryKnowledgeSearchLatencySLOBreached",
		"docs/runbooks/knowledge-pipeline.md#shared-worker-capacity", "docs/runbooks/knowledge-pipeline.md#ingest-and-security-scan",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Knowledge alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "library_id", "document_id", "page_id"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Knowledge alert rules contain high-cardinality label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/knowledge-rules.yml") || !strings.Contains(string(compose), "./prometheus/knowledge-rules.yml:/etc/prometheus/knowledge-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Knowledge rules")
	}
}

func TestMonitorOwnsSchedulerAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/scheduler-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainrySchedulerPendingCapacityCritical", "DomainrySchedulerWorkerSlotsExhausted", "DomainrySchedulerWorkerUnavailable",
		"DomainrySchedulerRunQueueNotConverging", "DomainrySchedulerExecutorDegraded", "DomainrySchedulerRunCompletionSLOBreached",
		"docs/runbooks/scheduler-capacity.md#pending-admission", "docs/runbooks/scheduler-capacity.md#run-recovery-queue",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Scheduler alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "definition_key", "run_id", "lease_owner", "target_url"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Scheduler alert rules contain high-cardinality label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/scheduler-rules.yml") || !strings.Contains(string(compose), "./prometheus/scheduler-rules.yml:/etc/prometheus/scheduler-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Scheduler rules")
	}
}

func TestMonitorOwnsNotificationAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/notification-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryNotificationProviderQuotaUnknown", "DomainryNotificationWorkerSlotsExhausted", "DomainryNotificationWorkerUnavailable",
		"DomainryNotificationDeliveryQueueNotConverging", "DomainryNotificationProviderDegraded", "DomainryNotificationDeliveryCompletionSLOBreached",
		"docs/runbooks/notification-delivery.md#provider-quota", "docs/runbooks/notification-delivery.md#delivery-recovery-queue",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Notification alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "recipient_id", "event_id", "delivery_id", "lease_owner", "provider_url"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Notification alert rules contain high-cardinality label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/notification-rules.yml") || !strings.Contains(string(compose), "./prometheus/notification-rules.yml:/etc/prometheus/notification-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Notification rules")
	}
}

func TestMonitorOwnsDataExchangeAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/data-exchange-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryDataExchangeWorkerSlotsExhausted", "DomainryDataExchangeWorkerUnavailable", "DomainryDataExchangeExecutionLimitMissing",
		"DomainryDataExchangeArtifactLimitMissing", "DomainryDataExchangeJobQueueNotConverging", "DomainryDataExchangeJobCompletionSLOBreached",
		"docs/runbooks/data-exchange-jobs.md#background-worker-capacity", "docs/runbooks/data-exchange-jobs.md#job-recovery-queue",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Data Exchange alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "actor_id", "job_id", "artifact_id", "object_key", "provider_key", "lease_owner"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Data Exchange alert rules contain high-cardinality label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/data-exchange-rules.yml") || !strings.Contains(string(compose), "./prometheus/data-exchange-rules.yml:/etc/prometheus/data-exchange-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Data Exchange rules")
	}
}

func TestMonitorOwnsReportAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/report-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryReportSnapshotConcurrencyLimitMissing", "DomainryReportSnapshotRecoveryNotConverging", "DomainryReportDataExchangeDegraded",
		"DomainryReportExportSubmissionSLOBreached", "DomainryReportSnapshotCompletionSLOBreached",
		"docs/runbooks/report-snapshots.md#snapshot-concurrency", "docs/runbooks/report-snapshots.md#export-ownership-and-dependency",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Report alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "report_key", "snapshot_id", "job_id", "artifact_id", "object_key", "lease_owner"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Report alert rules contain high-cardinality label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/report-rules.yml") || !strings.Contains(string(compose), "./prometheus/report-rules.yml:/etc/prometheus/report-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Report rules")
	}
}

func TestMonitorOwnsAuditAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/audit-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryAuditEventStorageLimitMissing", "DomainryAuditPersistenceDegraded", "DomainryAuditAppendSuccessSLOBreached",
		"docs/runbooks/audit-events.md#audit-event-storage", "docs/runbooks/audit-events.md#append-persistence",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Audit alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "actor_id", "event_id", "record_id", "operation_id", "payload", "idempotency_key"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Audit alert rules contain high-cardinality label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/audit-rules.yml") || !strings.Contains(string(compose), "./prometheus/audit-rules.yml:/etc/prometheus/audit-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Audit rules")
	}
}

func TestMonitorOwnsLifecycleAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/lifecycle-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryLifecycleWorkerSlotsExhausted", "DomainryLifecycleWorkerUnavailable", "DomainryLifecycleCleanupQueueNotConverging",
		"DomainryLifecycleCleanupQueueGrowing", "DomainryLifecycleCleanupCompletionSLOBreached",
		"docs/runbooks/lifecycle-cleanup.md#cleanup-worker-capacity", "docs/runbooks/lifecycle-cleanup.md#cleanup-recovery-queue",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Lifecycle alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "job_id", "policy_key", "resource_id", "lease_owner", "fencing_token", "hold_id"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Lifecycle alert rules contain high-cardinality label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/lifecycle-rules.yml") || !strings.Contains(string(compose), "./prometheus/lifecycle-rules.yml:/etc/prometheus/lifecycle-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Lifecycle rules")
	}
}

func TestMonitorOwnsMetadataAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/metadata-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryMetadataProjectionLagNotConverging", "DomainryMetadataProjectionIntegrityDrift",
		"DomainryMetadataProjectionPersistenceDegraded", "DomainryMetadataProjectionSuccessSLOBreached",
		"docs/runbooks/metadata-projection.md#projection-lag", "docs/runbooks/metadata-projection.md#catalog-integrity-drift",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Metadata alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "resource_key", "source_id", "version_id", "schema_hash", "payload"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Metadata alert rules contain high-cardinality label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/metadata-rules.yml") || !strings.Contains(string(compose), "./prometheus/metadata-rules.yml:/etc/prometheus/metadata-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Metadata rules")
	}
}

func TestMonitorOwnsPlaneAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/plane-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryPlaneHTTPCapacityExhausted", "DomainryPlaneBootstrapCapacityExhausted", "DomainryPlaneDeliveryArtifactLimitMissing",
		"DomainryPlaneApplicationDeliveryUnavailable", "DomainryPlaneDependencyTrainDrift", "DomainryPlaneDependencyTrainUnknown",
		"DomainryPlaneVerdentPassportUnavailable", "DomainryPlaneBootstrapSuccessSLOBreached",
		"docs/runbooks/plane-delivery.md#http-and-bootstrap-capacity", "docs/runbooks/plane-delivery.md#dependency-train-integrity",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Plane alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "project_id", "account_id", "access_token", "artifact_hash", "request_id"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Plane alert rules contain high-cardinality or secret label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/plane-rules.yml") || !strings.Contains(string(compose), "./prometheus/plane-rules.yml:/etc/prometheus/plane-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Plane rules")
	}
}

func TestMonitorOwnsEmbeddedLibraryEvidenceWithoutFakeTargets(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/library-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	ruleText := strings.ToLower(string(rules))
	for _, required := range []string{
		"domainrylibrarytelemetryseriesdropped", "domainrylibraryoperationfailureratiohigh",
		"domainry_library_operation_duration_seconds_count", "domainry_library_telemetry_dropped_series_total",
		"docs/runbooks/embedded-libraries.md#cardinality-budget", "docs/runbooks/embedded-libraries.md#sustained-operation-failures",
	} {
		if !strings.Contains(ruleText, required) {
			t.Fatalf("Embedded library alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "provider_key", "tool_key", "table_name", "query", "payload", "resource_id"} {
		if strings.Contains(ruleText, forbidden) {
			t.Fatalf("Embedded library rules contain unbounded dimension %q", forbidden)
		}
	}

	dashboard, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/grafana/provisioning/dashboards/json/embedded-libraries.json"))
	if err != nil {
		t.Fatal(err)
	}
	var dashboardDocument map[string]any
	if err = json.Unmarshal(dashboard, &dashboardDocument); err != nil {
		t.Fatal(err)
	}
	dashboardText := strings.ToLower(string(dashboard))
	for _, required := range []string{"library_operation_in_flight", "library_operation_duration_seconds", "library_telemetry_dropped_series_total", "runtime_db_query_duration_seconds"} {
		if !strings.Contains(dashboardText, required) {
			t.Fatalf("Embedded library dashboard is missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "provider_key", "tool_key", "table_name", "query="} {
		if strings.Contains(dashboardText, forbidden) {
			t.Fatalf("Embedded library dashboard contains unbounded dimension %q", forbidden)
		}
	}

	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/library-rules.yml") || !strings.Contains(string(compose), "./prometheus/library-rules.yml:/etc/prometheus/library-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned embedded library rules")
	}
	targets, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/targets/domainry.json"))
	if err != nil {
		t.Fatal(err)
	}
	targetText := strings.ToLower(string(targets))
	for _, fakeService := range []string{"domainry-foundation", "domainry-connectors", "domainry-tools", "domainry-orm"} {
		if strings.Contains(targetText, fakeService) {
			t.Fatalf("embedded library was registered as fake Prometheus target %q", fakeService)
		}
	}
}

func TestMonitorOwnsDeliveryAlertsAndRunbook(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/delivery-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryDeliveryAttachmentScopeNearLimit", "DomainryDeliveryAttachmentScopeExhausted", "DomainryDeliveryFeatureBacklogGrowing",
		"DomainryDeliveryReleaseReconciliationRequired", "DomainryDeliveryReleaseArtifactIntegrityDrift", "DomainryDeliveryDeploymentCompletionSLOBreached",
		"docs/runbooks/delivery-lifecycle.md#attachment-scope-capacity", "docs/runbooks/delivery-lifecycle.md#release-reconciliation",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Delivery alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "product_id", "feature_id", "release_id", "attempt_id", "environment_ref", "model_sha256"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Delivery alert rules contain high-cardinality or sensitive label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/delivery-rules.yml") || !strings.Contains(string(compose), "./prometheus/delivery-rules.yml:/etc/prometheus/delivery-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Delivery rules")
	}
}

func TestMonitorOwnsIMAlertsAndRunbookWithoutInventingAQueue(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/im-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryIMDatabasePoolPressure", "DomainryIMDatabasePoolExhausted", "DomainryIMMessagePersistenceDegraded", "DomainryIMMessageDeliverySLOBreached",
		"docs/runbooks/im-delivery.md#database-pool-capacity", "docs/runbooks/im-delivery.md#synchronous-message-persistence",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("IM alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"workspace_id", "user_id", "thread_id", "message_id", "session_id", "send_queue", "provider_quota"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("IM alert rules contain a high-cardinality label or invented signal %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/im-rules.yml") || !strings.Contains(string(compose), "./prometheus/im-rules.yml:/etc/prometheus/im-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned IM rules")
	}
}

func TestMonitorOwnsEvaluationAlertsWithoutAFakeAlwaysOnTarget(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	rules, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/evaluation-rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(rules)
	for _, required := range []string{
		"DomainryEvaluationModelCallBudgetCritical", "DomainryEvaluationCostBudgetCritical", "DomainryEvaluationRunPlanNotConverging",
		"DomainryEvaluationRunOutcomesDegraded", "DomainryEvaluationRunUnavailable", "DomainryEvaluationAttemptSuccessSLOBreached",
		"docs/runbooks/evaluation-runs.md#model-call-and-cost-budgets", "docs/runbooks/evaluation-runs.md#in-memory-run-plan",
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("Evaluation alert assets are missing %q", required)
		}
	}
	for _, forbidden := range []string{"case_id", "agent_id", "run_id", "workspace_id", "prompt", "response_body"} {
		if strings.Contains(strings.ToLower(text), forbidden) {
			t.Fatalf("Evaluation rules contain a high-cardinality or payload label %q", forbidden)
		}
	}
	prometheus, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/prometheus.yml"))
	if err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prometheus), "/etc/prometheus/evaluation-rules.yml") || !strings.Contains(string(compose), "./prometheus/evaluation-rules.yml:/etc/prometheus/evaluation-rules.yml:ro") {
		t.Fatal("Prometheus does not load the Monitor-owned Evaluation rules")
	}
	targets, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/prometheus/targets/domainry.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(targets)), "domainry-evaluation") {
		t.Fatal("Evaluation CLI was registered as a fake always-on Prometheus target")
	}
}

func TestOTelTraceEgressIsFailClosedAndOwnerEvidenceIsInterlinked(t *testing.T) {
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve architecture test source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	collector, err := os.ReadFile(filepath.Join(root, "deploy/private-local/observability/otel-collector/collector.yml"))
	if err != nil {
		t.Fatal(err)
	}
	collectorText := string(collector)
	for _, required := range []string{
		"filter/drop-span-events:",
		"spanevent.name == spanevent.name",
		`set(status.message, "")`,
		`set(trace_state, "")`,
		`set(name, "operation")`,
		"keep_keys(attributes,",
		"truncate_all(attributes, 256)",
		"processors: [memory_limiter, resource/domainry, filter/drop-span-events, transform/sanitize, tail_sampling, batch]",
	} {
		if !strings.Contains(collectorText, required) {
			t.Fatalf("Collector security policy is missing %q", required)
		}
	}
	if strings.Count(collectorText, "error_mode: propagate") < 2 {
		t.Fatal("Collector sanitize and event-drop policies must fail closed")
	}
	for _, required := range []string{
		"domainry.span.kind", "domainry.content.reference", "domainry.step", "domainry.attempt", "domainry.tool.name", "domainry.finish_reason", "domainry.evaluation.summary",
		"domainry.dependency.kind", "domainry.db.role", "domainry.library",
		"domainry.gen_ai.first_token_ms", "gen_ai.system", "gen_ai.request.model", "gen_ai.response.model",
		"gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "gen_ai.usage.total_tokens", "gen_ai.usage.cost_usd",
	} {
		if !strings.Contains(collectorText, required) {
			t.Fatalf("Collector Agent trace allowlist is missing %q", required)
		}
	}
	for _, forbidden := range []string{
		"gen_ai.prompt", "gen_ai.completion", "db.statement", "db.query.text", "tool.arguments", "tool.result",
		"request.body", "response.body", "content_reference", "authorization", "cookie", "api_key", "password",
	} {
		if strings.Contains(strings.ToLower(collectorText), forbidden) {
			t.Fatalf("Collector allowlist contains forbidden raw-content field %q", forbidden)
		}
	}

	frontend, err := os.ReadFile(filepath.Join(root, "frontend/src/App.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	frontendText := string(frontend)
	for _, required := range []string{
		`<MonitorLink route="capacity" filters={{ owner: item.owner }}>`,
		`<MonitorLink route="alerts" filters={{ owner: item.owner }}>`,
		`<MonitorLink route="traces" filters={{ owner: item.owner, service: item.service }}>`,
		`<MonitorLink route="services" filters={{ owner: trace.owner }}>`,
	} {
		if !strings.Contains(frontendText, required) {
			t.Fatalf("Owner evidence interlink is missing %q", required)
		}
	}
}
