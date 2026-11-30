package inference

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

func TestClientSendsFixedEvidenceRequestAndParsesStrictJSON(t *testing.T) {
	var received completionRequest
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.Header.Get("Authorization") != "Bearer api-secret" || request.Header.Get("Content-Type") != "application/json" {
			t.Errorf("method=%s headers=%v", request.Method, request.Header)
		}
		if err := json.NewDecoder(request.Body).Decode(&received); err != nil {
			t.Error(err)
		}
		response.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(response).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": `{"summary":"容量接近上限。","suggested_checks":["检查消费速率"],"uncertainties":["缺少依赖延迟证据"]}`}}}})
	}))
	defer server.Close()
	client, err := NewClient(Config{Endpoint: server.URL + "/v1/chat/completions", Model: "gpt-safe", APIKey: []byte("api-secret")})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Summarize(t.Context(), monitoring.DiagnosisSummaryEvidence{ContractVersion: monitoring.DiagnosisEvidenceContractVersion, Severity: monitoring.SeverityWarning})
	if err != nil || result.Summary != "容量接近上限。" || len(result.SuggestedChecks) != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if received.Model != "gpt-safe" || received.Temperature != 0 || received.MaxTokens != maximumCompletionTokens || len(received.Messages) != 2 {
		t.Fatalf("request=%+v", received)
	}
	if !strings.Contains(received.Messages[0].Content, "strict JSON") || !strings.Contains(received.Messages[1].Content, monitoring.DiagnosisEvidenceContractVersion) {
		t.Fatalf("messages=%+v", received.Messages)
	}
}

func TestClientRejectsInvalidConfigurationAndUntrustedResponses(t *testing.T) {
	for name, config := range map[string]Config{
		"insecure_remote": {Endpoint: "http://example.com/v1/chat/completions", Model: "gpt-safe", APIKey: []byte("secret")},
		"invalid_model":   {Endpoint: "https://example.com/v1/chat/completions", Model: "bad model", APIKey: []byte("secret")},
		"newline_key":     {Endpoint: "https://example.com/v1/chat/completions", Model: "gpt-safe", APIKey: []byte("secret\nvalue")},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewClient(config); err == nil {
				t.Fatal("invalid config accepted")
			}
		})
	}

	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(response).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"summary":"unsafe","suggested_checks":[],"uncertainties":[],"extra":"not allowed"}`}}}})
	}))
	defer server.Close()
	client, err := NewClient(Config{Endpoint: server.URL, Model: "gpt-safe", APIKey: []byte("secret")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Summarize(t.Context(), monitoring.DiagnosisSummaryEvidence{}); err == nil || strings.Contains(err.Error(), "unsafe") {
		t.Fatalf("err=%v", err)
	}
}
