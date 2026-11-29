package grafana

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTraceLinkUsesFixedDatasourceAndBoundedRange(t *testing.T) {
	builder, err := NewLinkBuilder(Config{PublicURL: "http://127.0.0.1:3000", TempoUID: "tempo", Organization: 1, TimePadding: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	link, err := builder.Trace("0123456789abcdef0123456789abcdef", start, start.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(link.GrafanaURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Path != "/explore" || parsed.Query().Get("schemaVersion") != "1" || parsed.Query().Get("orgId") != "1" {
		t.Fatalf("unexpected URL %s", link.GrafanaURL)
	}
	var panes map[string]struct {
		Datasource string `json:"datasource"`
		Queries    []struct {
			Query      string `json:"query"`
			QueryType  string `json:"queryType"`
			Datasource struct {
				UID  string `json:"uid"`
				Type string `json:"type"`
			} `json:"datasource"`
		} `json:"queries"`
		Range map[string]string `json:"range"`
	}
	if err := json.Unmarshal([]byte(parsed.Query().Get("panes")), &panes); err != nil {
		t.Fatal(err)
	}
	pane := panes["trace"]
	if pane.Datasource != "tempo" || len(pane.Queries) != 1 || pane.Queries[0].Query != link.TraceID || pane.Queries[0].QueryType != "traceql" || pane.Queries[0].Datasource.UID != "tempo" || pane.Queries[0].Datasource.Type != "tempo" {
		t.Fatalf("unexpected panes %#v", panes)
	}
	if pane.Range["from"] != "1795946340000" || pane.Range["to"] != "1795946463000" {
		t.Fatalf("unexpected range %#v", pane.Range)
	}
}

func TestTraceLinkRejectsUntrustedInputs(t *testing.T) {
	if _, err := NewLinkBuilder(Config{PublicURL: "http://grafana:3000?x=1", TempoUID: "tempo"}); err == nil {
		t.Fatal("expected public URL rejection")
	}
	if _, err := NewLinkBuilder(Config{PublicURL: "http://grafana:3000", TempoUID: `tempo&query={}`}); err == nil {
		t.Fatal("expected datasource rejection")
	}
	builder, err := NewLinkBuilder(Config{PublicURL: "http://127.0.0.1:3000", TempoUID: "tempo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := builder.Trace(`0123\"&query={}`, time.Time{}, time.Time{}); err == nil {
		t.Fatal("expected trace ID rejection")
	}
	link, err := builder.Trace(strings.Repeat("a", 32), time.Time{}, time.Time{})
	if err != nil || !strings.Contains(link.GrafanaURL, "now-1h") {
		t.Fatalf("link=%#v err=%v", link, err)
	}
}
