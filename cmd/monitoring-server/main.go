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
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/selfmetrics"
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
	publicAddress := strings.TrimSpace(os.Getenv("ADDR"))
	if publicAddress == "" {
		publicAddress = ":8090"
	}
	opsAddress := strings.TrimSpace(os.Getenv("MONITOR_OPS_ADDR"))
	if opsAddress == "" {
		opsAddress = ":8093"
	}
	if publicAddress == opsAddress {
		return errors.New("Monitor public and ops listeners must use different addresses")
	}
	metrics := selfmetrics.New()
	if err = observability.RegisterMetricsProvider(metrics); err != nil {
		return err
	}
	startupFailure = logging.Failure{Stage: "module_assembly"}
	queryService, err := openQueryService(metrics)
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
	publicServer := &http.Server{Addr: publicAddress, Handler: observability.Handler("public", metrics.HTTP(handler.Routes())), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	opsServer := &http.Server{Addr: opsAddress, Handler: observability.Handler("ops", http.NotFoundHandler()), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	startupFailure = logging.Failure{Stage: "listener_bind", Dependency: "public_listener"}
	publicListener, err := net.Listen("tcp", publicAddress)
	if err != nil {
		return err
	}
	startupFailure = logging.Failure{Stage: "listener_bind", Dependency: "ops_listener"}
	opsListener, err := net.Listen("tcp", opsAddress)
	if err != nil {
		_ = publicListener.Close()
		return err
	}
	type serverFailure struct {
		listener string
		err      error
	}
	serveErr := make(chan serverFailure, 2)
	go func() { serveErr <- serverFailure{listener: "public", err: publicServer.Serve(publicListener)} }()
	go func() { serveErr <- serverFailure{listener: "ops", err: opsServer.Serve(opsListener)} }()
	started = true
	observability.Started(lifecycle, map[string]any{"listener_groups": []string{"public", "ops"}})
	shutdown := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return errors.Join(publicServer.Shutdown(ctx), opsServer.Shutdown(ctx))
	}
	select {
	case <-lifecycle.Done():
		observability.Stopping(context.Background(), map[string]any{"reason": "signal"})
		return shutdown()
	case failure := <-serveErr:
		shutdownErr := shutdown()
		if errors.Is(failure.err, http.ErrServerClosed) {
			return shutdownErr
		}
		return errors.Join(errors.New("Monitor "+failure.listener+" listener stopped"), failure.err, shutdownErr)
	}
}

func openQueryService(metrics *selfmetrics.Collector) (*monitoringapplication.QueryService, error) {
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
		Metrics: metrics.MetricReader(prometheusClient), Alerts: metrics.AlertReader(alertmanagerClient),
		Traces: metrics.TraceReader(tempoClient), Logs: metrics.LogReader(lokiClient), Links: links,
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
