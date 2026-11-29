// Package grafana owns safe, server-generated links into the provisioned
// Grafana Tempo datasource. No browser-controlled query text or datasource UID
// reaches the generated Explore state.
package grafana

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

var (
	traceIDPattern   = regexp.MustCompile(`^[a-f0-9]{16,32}$`)
	datasourceUID    = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
	maximumTimeRange = 24 * time.Hour
)

type Config struct {
	PublicURL    string
	TempoUID     string
	Organization int
	TimePadding  time.Duration
}

type LinkBuilder struct {
	baseURL      *url.URL
	tempoUID     string
	organization int
	timePadding  time.Duration
}

func NewLinkBuilder(config Config) (*LinkBuilder, error) {
	base, err := url.Parse(strings.TrimRight(strings.TrimSpace(config.PublicURL), "/"))
	if err != nil || base.Scheme == "" || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, errors.New("Grafana public URL is invalid")
	}
	uid := strings.TrimSpace(config.TempoUID)
	if !datasourceUID.MatchString(uid) {
		return nil, errors.New("Grafana Tempo datasource UID is invalid")
	}
	organization := config.Organization
	if organization <= 0 {
		organization = 1
	}
	padding := config.TimePadding
	if padding < 0 || padding > time.Hour {
		return nil, errors.New("Grafana trace time padding is invalid")
	}
	if padding == 0 {
		padding = 5 * time.Minute
	}
	return &LinkBuilder{baseURL: base, tempoUID: uid, organization: organization, timePadding: padding}, nil
}

func (builder *LinkBuilder) Trace(traceID string, startedAt, endedAt time.Time) (monitoring.TraceLink, error) {
	traceID = strings.ToLower(strings.TrimSpace(traceID))
	if !traceIDPattern.MatchString(traceID) {
		return monitoring.TraceLink{}, errors.New("trace ID is invalid")
	}
	if startedAt.IsZero() != endedAt.IsZero() || (!startedAt.IsZero() && (!endedAt.After(startedAt) || endedAt.Sub(startedAt) > maximumTimeRange)) {
		return monitoring.TraceLink{}, errors.New("trace time range is invalid")
	}
	from, to := "now-1h", "now"
	if !startedAt.IsZero() {
		from = strconv.FormatInt(startedAt.Add(-builder.timePadding).UTC().UnixMilli(), 10)
		to = strconv.FormatInt(endedAt.Add(builder.timePadding).UTC().UnixMilli(), 10)
	}
	panes := map[string]any{
		"trace": map[string]any{
			"datasource": builder.tempoUID,
			"queries": []any{map[string]any{
				"refId":      "A",
				"datasource": map[string]string{"uid": builder.tempoUID, "type": "tempo"},
				"queryType":  "traceql",
				"query":      traceID,
			}},
			"range": map[string]string{"from": from, "to": to},
		},
	}
	encodedPanes, err := json.Marshal(panes)
	if err != nil {
		return monitoring.TraceLink{}, errors.New("encode Grafana Explore state")
	}
	target := *builder.baseURL
	target.Path = strings.TrimRight(target.Path, "/") + "/explore"
	query := target.Query()
	query.Set("panes", string(encodedPanes))
	query.Set("schemaVersion", "1")
	query.Set("orgId", strconv.Itoa(builder.organization))
	target.RawQuery = query.Encode()
	return monitoring.TraceLink{TraceID: traceID, StartedAt: startedAt.UTC(), EndedAt: endedAt.UTC(), GrafanaURL: target.String()}, nil
}
