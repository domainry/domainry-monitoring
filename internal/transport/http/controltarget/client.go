package controltarget

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/domainry/domainry-foundation/telemetry"
	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
	monitoringapplication "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

const (
	controlPath             = "/monitoring/v2/controls/execute"
	defaultTimeout          = 15 * time.Second
	defaultMaxResponseBytes = int64(2 << 20)
)

type Config struct {
	Endpoint         string
	Timeout          time.Duration
	MaxResponseBytes int64
	HTTPClient       *http.Client
}

type Client struct {
	endpoint         string
	timeout          time.Duration
	maxResponseBytes int64
	httpClient       *http.Client
}

func NewClient(config Config) (*Client, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(config.Endpoint), "/")
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, errors.New("Monitoring control target endpoint is invalid")
	}
	if parsed.Scheme == "http" && !internalHTTPHost(parsed.Hostname()) {
		return nil, errors.New("Monitoring control target HTTP endpoint must be loopback or internal DNS")
	}
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxResponseBytes := config.MaxResponseBytes
	if maxResponseBytes <= 0 {
		maxResponseBytes = defaultMaxResponseBytes
	}
	httpClient := config.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}
	return &Client{
		endpoint: endpoint, timeout: timeout, maxResponseBytes: maxResponseBytes,
		httpClient: telemetry.InstrumentHTTPClient(httpClient, "github.com/domainry/domainry-monitoring/internal/infrastructure/controltarget"),
	}, nil
}

func (client *Client) Execute(ctx context.Context, request monitoringcontract.ControlRequest, credential monitoringapplication.ControlCredential, idempotencyKey string) (monitoringcontract.ControlReceipt, error) {
	if err := request.Validate(); err != nil {
		return monitoringcontract.ControlReceipt{}, monitoringcontract.NewControlError(monitoringcontract.ControlErrorInvalid, err)
	}
	if err := monitoringcontract.ValidateControlIdempotencyKey(idempotencyKey); err != nil {
		return monitoringcontract.ControlReceipt{}, monitoringcontract.NewControlError(monitoringcontract.ControlErrorInvalid, err)
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return monitoringcontract.ControlReceipt{}, monitoringcontract.NewControlError(monitoringcontract.ControlErrorInvalid, err)
	}
	requestContext, cancel := context.WithTimeout(ctx, client.timeout)
	defer cancel()
	requestContext = telemetry.WithHTTPClientOperation(requestContext, "monitoring.control.execute")
	httpRequest, err := http.NewRequestWithContext(requestContext, http.MethodPost, client.endpoint+controlPath, bytes.NewReader(payload))
	if err != nil {
		return monitoringcontract.ControlReceipt{}, monitoringcontract.NewControlError(monitoringcontract.ControlErrorUnavailable, err)
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Authorization", credential.Authorization)
	httpRequest.Header.Set("X-Workspace-ID", credential.WorkspaceID)
	httpRequest.Header.Set("Idempotency-Key", idempotencyKey)
	response, err := client.httpClient.Do(httpRequest)
	if err != nil {
		return monitoringcontract.ControlReceipt{}, monitoringcontract.NewControlError(monitoringcontract.ControlErrorUnavailable, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		code := monitoringcontract.ControlErrorUnavailable
		switch response.StatusCode {
		case http.StatusBadRequest:
			code = monitoringcontract.ControlErrorInvalid
		case http.StatusUnauthorized, http.StatusForbidden:
			code = monitoringcontract.ControlErrorDenied
		case http.StatusNotFound:
			code = monitoringcontract.ControlErrorNotFound
		case http.StatusConflict:
			code = monitoringcontract.ControlErrorConflict
		}
		return monitoringcontract.ControlReceipt{}, monitoringcontract.NewControlError(code, fmt.Errorf("Monitoring control target returned status %d", response.StatusCode))
	}
	responsePayload, err := io.ReadAll(io.LimitReader(response.Body, client.maxResponseBytes+1))
	if err != nil {
		return monitoringcontract.ControlReceipt{}, monitoringcontract.NewControlError(monitoringcontract.ControlErrorUnavailable, err)
	}
	if int64(len(responsePayload)) > client.maxResponseBytes {
		return monitoringcontract.ControlReceipt{}, monitoringcontract.NewControlError(monitoringcontract.ControlErrorUnavailable, errors.New("Monitoring control target response is too large"))
	}
	var receipt monitoringcontract.ControlReceipt
	decoder := json.NewDecoder(bytes.NewReader(responsePayload))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&receipt); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return monitoringcontract.ControlReceipt{}, monitoringcontract.NewControlError(monitoringcontract.ControlErrorUnavailable, errors.New("Monitoring control target response is invalid"))
	}
	if err = receipt.ValidateFor(request); err != nil {
		return monitoringcontract.ControlReceipt{}, monitoringcontract.NewControlError(monitoringcontract.ControlErrorUnavailable, err)
	}
	return receipt, nil
}

func internalHTTPHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "host.docker.internal" || (!strings.Contains(host, ".") && !strings.Contains(host, ":"))
}
