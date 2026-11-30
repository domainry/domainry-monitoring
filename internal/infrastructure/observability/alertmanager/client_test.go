package alertmanager

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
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

func TestEnsureMaintenanceCreatesExactSilenceAndReusesIt(t *testing.T) {
	var posted bytes.Buffer
	getCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/api/v2/silences":
			getCalls++
			if getCalls == 1 {
				_, _ = response.Write([]byte(`[]`))
				return
			}
			_, _ = response.Write([]byte(`[{
          "id":"silence-1","createdBy":"domainry-monitor","comment":"domainry-monitor maintenance/maintenance_0123456789abcdef0123456789abcdef",
          "matchers":[{"name":"alertname","value":"DomainryQueueStalled","isRegex":false,"isEqual":true},{"name":"owner","value":"report","isRegex":false,"isEqual":true},{"name":"service_name","value":"domainry-runtime","isRegex":false,"isEqual":true}],"status":{"state":"active"}
        }]`))
		case request.Method == http.MethodPost && request.URL.Path == "/api/v2/silences":
			posted.Reset()
			_, _ = posted.ReadFrom(request.Body)
			_, _ = response.Write([]byte(`{"silenceID":"silence-1"}`))
		default:
			response.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	window := monitoring.MaintenanceWindow{ID: "maintenance_0123456789abcdef0123456789abcdef", Scope: monitoring.MaintenanceScope{Owner: "report", Service: "domainry-runtime", AlertName: "DomainryQueueStalled"}, StartsAt: time.Now().UTC(), EndsAt: time.Now().UTC().Add(time.Hour)}
	id, err := client.Ensure(t.Context(), window)
	if err != nil || id != "silence-1" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	if !bytes.Contains(posted.Bytes(), []byte(`"name":"owner"`)) || !bytes.Contains(posted.Bytes(), []byte(`"isEqual":true`)) || bytes.Contains(posted.Bytes(), []byte(`"isRegex":true`)) {
		t.Fatalf("posted=%s", posted.String())
	}
	id, err = client.Ensure(t.Context(), window)
	if err != nil || id != "silence-1" || getCalls != 2 {
		t.Fatalf("reused id=%q calls=%d err=%v", id, getCalls, err)
	}
}

func TestDeleteMaintenanceTreatsMissingSilenceAsIdempotent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodDelete || request.URL.Path != "/api/v2/silence/silence-1" {
			t.Fatalf("request=%s %s", request.Method, request.URL.Path)
		}
		response.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Delete(t.Context(), "silence-1"); err != nil {
		t.Fatal(err)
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
