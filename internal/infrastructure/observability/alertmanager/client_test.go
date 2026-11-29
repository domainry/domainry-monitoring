package alertmanager

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestActiveProjectsAlertsAndKeepsSuppressionExplicit(t *testing.T) {
	queries := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		queries <- request.URL.RawQuery
		_ = json.NewEncoder(response).Encode([]map[string]any{{
			"labels":      map[string]string{"alertname": "DomainryTargetDown", "severity": "critical", "owner": "runtime", "service_name": "domainry-runtime"},
			"annotations": map[string]string{"summary": "Runtime down", "description": "No fresh scrape", "runbook_url": "docs/runbooks/target-down.md", "dashboard_url": "/monitor/services"},
			"startsAt":    "2026-11-29T15:00:00Z", "endsAt": "2099-01-01T00:00:00Z", "fingerprint": "abc123",
			"status": map[string]any{"state": "suppressed", "silencedBy": []string{"silence-1"}, "inhibitedBy": []string{}},
		}})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	alerts, err := client.Active(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 || alerts[0].State != "suppressed" || alerts[0].Owner != "runtime" || alerts[0].RunbookURL == "" {
		t.Fatalf("alerts=%#v", alerts)
	}
	query := <-queries
	for _, expected := range []string{"active=true", "silenced=true", "inhibited=true"} {
		if !strings.Contains(query, expected) {
			t.Fatalf("query=%q missing %q", query, expected)
		}
	}
}

func TestActiveDoesNotLeakBackendBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusServiceUnavailable)
		_, _ = response.Write([]byte("secret-alertmanager-body"))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client(), Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Active(t.Context())
	if err == nil || strings.Contains(err.Error(), "secret-alertmanager-body") {
		t.Fatalf("error=%v", err)
	}
}
