// Package inference implements the optional, server-side AI diagnosis adapter.
// The browser never supplies a prompt; callers can only submit the typed
// DiagnosisSummaryEvidence contract assembled by the monitoring application.
package inference

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/domainry/domainry-foundation/safehttp"
	"github.com/domainry/domainry-foundation/telemetry"
	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

const (
	defaultTimeout          = 8 * time.Second
	maximumResponseBytes    = int64(64 << 10)
	maximumRequestBytes     = 64 << 10
	maximumCompletionTokens = 600
)

var stableModel = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/-]{0,127}$`)

type Config struct {
	Endpoint   string
	Model      string
	APIKey     []byte
	HTTPClient *http.Client
	Timeout    time.Duration
}

type Client struct {
	endpoint   string
	model      string
	authorizer string
	httpClient *http.Client
	timeout    time.Duration
}

func NewClient(config Config) (*Client, error) {
	endpoint := strings.TrimSpace(config.Endpoint)
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, errors.New("AI diagnosis endpoint is invalid")
	}
	if parsed.Scheme == "http" && !literalLoopback(parsed.Hostname()) {
		return nil, errors.New("AI diagnosis HTTP endpoint must use a literal loopback address")
	}
	model := strings.TrimSpace(config.Model)
	if !stableModel.MatchString(model) {
		return nil, errors.New("AI diagnosis model is invalid")
	}
	apiKey := strings.TrimSpace(string(config.APIKey))
	if apiKey == "" || len(apiKey) > 4096 || strings.ContainsAny(apiKey, "\r\n") {
		return nil, errors.New("AI diagnosis credential is invalid")
	}
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	httpClient := config.HTTPClient
	if httpClient == nil {
		httpClient = safehttp.NewClient(safehttp.Policy{AllowLiteralLoopback: literalLoopback(parsed.Hostname()), AllowedHosts: []string{parsed.Hostname()}})
	}
	clone := *httpClient
	clone.Timeout = timeout
	clone.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("AI diagnosis redirects are disabled") }
	httpClient = &clone
	if config.HTTPClient == nil {
		httpClient = telemetry.InstrumentHTTPClientWithOptions(httpClient, "domainry-monitoring.ai-diagnosis", telemetry.HTTPClientInstrumentationOptions{DisableDiagnosticContent: true})
	}
	return &Client{endpoint: endpoint, model: model, authorizer: "Bearer " + apiKey, httpClient: httpClient, timeout: timeout}, nil
}

func (client *Client) Model() string { return client.model }

func (client *Client) Summarize(ctx context.Context, evidence monitoring.DiagnosisSummaryEvidence) (monitoring.DiagnosisInference, error) {
	requestBody := completionRequest{
		Model: client.model, Temperature: 0, MaxTokens: maximumCompletionTokens,
		Messages: []completionMessage{
			{Role: "system", Content: "You are an operations diagnosis summarizer. Use only the supplied deterministic evidence. Do not invent missing values or claim certainty. Respond in Simplified Chinese as one strict JSON object with exactly summary, suggested_checks, and uncertainties. suggested_checks and uncertainties must be arrays with at most five short strings."},
			{Role: "user", Content: mustJSON(evidence)},
		},
	}
	payload, err := json.Marshal(requestBody)
	if err != nil || len(payload) > maximumRequestBytes {
		return monitoring.DiagnosisInference{}, errors.New("AI diagnosis request is invalid")
	}
	requestContext, cancel := context.WithTimeout(ctx, client.timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestContext, http.MethodPost, client.endpoint, bytes.NewReader(payload))
	if err != nil {
		return monitoring.DiagnosisInference{}, errors.New("create AI diagnosis request")
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", client.authorizer)
	response, err := client.httpClient.Do(request)
	if err != nil {
		return monitoring.DiagnosisInference{}, errors.New("AI diagnosis dependency unavailable")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maximumResponseBytes))
		return monitoring.DiagnosisInference{}, errors.New("AI diagnosis dependency rejected request")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maximumResponseBytes+1))
	if err != nil || len(body) > int(maximumResponseBytes) {
		return monitoring.DiagnosisInference{}, errors.New("AI diagnosis response is invalid")
	}
	var completion completionResponse
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err = decoder.Decode(&completion); err != nil || decoder.Decode(&struct{}{}) != io.EOF || len(completion.Choices) == 0 {
		return monitoring.DiagnosisInference{}, errors.New("AI diagnosis response is invalid")
	}
	content := strings.TrimSpace(completion.Choices[0].Message.Content)
	var result monitoring.DiagnosisInference
	decoder = json.NewDecoder(strings.NewReader(content))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&result); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return monitoring.DiagnosisInference{}, errors.New("AI diagnosis content is invalid")
	}
	return result, nil
}

type completionRequest struct {
	Model       string              `json:"model"`
	Messages    []completionMessage `json:"messages"`
	Temperature float64             `json:"temperature"`
	MaxTokens   int                 `json:"max_tokens"`
}

type completionMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type completionResponse struct {
	Choices []struct {
		Message completionMessage `json:"message"`
	} `json:"choices"`
}

func mustJSON(value any) string {
	payload, err := json.Marshal(value)
	if err != nil {
		return "{}"
	}
	return string(payload)
}

func literalLoopback(host string) bool {
	address, err := netip.ParseAddr(strings.TrimSpace(host))
	return err == nil && address.Unmap().IsLoopback()
}
