package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/domainry/domainry-foundation/logging"
	"github.com/domainry/domainry-foundation/processhost"
	identitysdk "github.com/domainry/domainry-identity-sdk"
	identityremote "github.com/domainry/domainry-identity-sdk/remote"
	monitoringapplication "github.com/domainry/domainry-monitoring/internal/application/monitoring"
	monitoringsaas "github.com/domainry/domainry-monitoring/internal/assembly/saas"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/alertmanager"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/grafana"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/loki"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/prometheus"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/tempo"
)

func main() {
	if run() != nil {
		os.Exit(1)
	}
}

func run() (runErr error) {
	lifecycle, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	observability, err := processhost.Open(lifecycle, processhost.Config{ServiceName: "domainry-monitoring"})
	if err != nil {
		return err
	}
	started := false
	startupFailure := logging.Failure{Stage: "configuration_validate"}
	defer func() {
		if !started && runErr != nil {
			observability.StartFailed(context.Background(), runErr, startupFailure)
			runErr = errors.Join(runErr, observability.Close(context.Background(), nil))
			return
		}
		runErr = observability.Finish(context.Background(), nil, runErr)
	}()
	address := strings.TrimSpace(os.Getenv("ADDR"))
	if address == "" {
		address = ":8090"
	}
	startupFailure = logging.Failure{Stage: "module_assembly"}
	queryService, err := openQueryService()
	if err != nil {
		return err
	}
	webRoot := strings.TrimSpace(os.Getenv("MONITOR_WEB_ROOT"))
	if webRoot == "" {
		if info, statErr := os.Stat("/app/web"); statErr == nil && info.IsDir() {
			webRoot = "/app/web"
		}
	}
	allowLocalRead, err := strconv.ParseBool(firstNonEmpty(os.Getenv("MONITOR_LOCAL_READ_ONLY"), "false"))
	if err != nil {
		return errors.New("MONITOR_LOCAL_READ_ONLY must be a boolean")
	}
	var productIdentity *monitoringsaas.IdentityBoundary
	if !allowLocalRead {
		identityConfig := identityremote.ConfigFromEnvironment()
		application := identitysdk.ApplicationRef{
			WorkspaceID:    identitysdk.WorkspaceID(strings.TrimSpace(identityConfig.WorkspaceID)),
			ApplicationKey: identitysdk.ApplicationKey(strings.TrimSpace(identityConfig.Audience)),
		}
		productIdentity, err = monitoringsaas.OpenIdentityBoundary(lifecycle, identityremote.NewFactory(identityConfig), application)
		if err != nil {
			return err
		}
		defer func() {
			runErr = errors.Join(runErr, productIdentity.Close(context.Background()))
		}()
	}
	var productGuard monitoringsaas.ProductGuard
	if productIdentity != nil {
		productGuard = productIdentity.ProductGuard()
	}
	handler, err := monitoringsaas.New(monitoringsaas.Options{
		Queries: queryService, WebRoot: webRoot,
		AllowUnauthenticatedRead: allowLocalRead, ProductGuard: productGuard,
	})
	if err != nil {
		return err
	}
	server := &http.Server{Addr: address, Handler: observability.Handler("public", handler.Routes()), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	startupFailure = logging.Failure{Stage: "listener_bind", Dependency: "public_listener"}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	started = true
	observability.Started(lifecycle, map[string]any{"listener_group": "public"})
	select {
	case <-lifecycle.Done():
		observability.Stopping(context.Background(), map[string]any{"reason": "signal"})
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

func openQueryService() (*monitoringapplication.QueryService, error) {
	prometheusClient, err := prometheus.NewClient(prometheus.Config{Endpoint: firstNonEmpty(os.Getenv("PROMETHEUS_ORIGIN"), "http://127.0.0.1:9090")})
	if err != nil {
		return nil, err
	}
	alertmanagerClient, err := alertmanager.NewClient(alertmanager.Config{Endpoint: firstNonEmpty(os.Getenv("ALERTMANAGER_ORIGIN"), "http://127.0.0.1:9093")})
	if err != nil {
		return nil, err
	}
	tempoClient, err := tempo.NewClient(tempo.Config{Endpoint: firstNonEmpty(os.Getenv("TEMPO_ORIGIN"), "http://127.0.0.1:3200")})
	if err != nil {
		return nil, err
	}
	lokiClient, err := loki.NewClient(loki.Config{
		Endpoint: firstNonEmpty(os.Getenv("LOKI_ORIGIN"), "http://127.0.0.1:3100"),
		Tenant:   firstNonEmpty(os.Getenv("LOKI_TENANT"), "runtime|critical"),
	})
	if err != nil {
		return nil, err
	}
	organization, err := strconv.Atoi(firstNonEmpty(os.Getenv("GRAFANA_ORG_ID"), "1"))
	if err != nil || organization <= 0 {
		return nil, errors.New("GRAFANA_ORG_ID must be a positive integer")
	}
	links, err := grafana.NewLinkBuilder(grafana.Config{
		PublicURL: firstNonEmpty(os.Getenv("GRAFANA_PUBLIC_URL"), "http://127.0.0.1:3000"),
		TempoUID:  firstNonEmpty(os.Getenv("GRAFANA_TEMPO_UID"), "tempo"), Organization: organization,
	})
	if err != nil {
		return nil, err
	}
	return monitoringapplication.NewQueryService(monitoringapplication.QueryDependencies{
		Metrics: prometheusClient, Alerts: alertmanagerClient, Traces: tempoClient, Logs: lokiClient, Links: links,
	})
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
