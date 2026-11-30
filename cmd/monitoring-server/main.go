package main

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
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
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/inference"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/loki"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/prometheus"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/selfmetrics"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/tempo"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/operatorstate"
	"github.com/domainry/domainry-monitoring/internal/transport/http/controltarget"
	_ "modernc.org/sqlite"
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
	allowLocalRead, err := strconv.ParseBool(firstNonEmpty(os.Getenv("MONITOR_LOCAL_READ_ONLY"), "false"))
	if err != nil {
		return errors.New("MONITOR_LOCAL_READ_ONLY must be a boolean")
	}
	startupFailure = logging.Failure{Stage: "module_assembly"}
	queryService, alertReader, traceReader, alertmanagerClient, err := openQueryService(metrics)
	if err != nil {
		return err
	}
	diagnosisProvider, err := openDiagnosisInferenceProvider()
	if err != nil {
		return err
	}
	diagnosisSummaries, err := monitoringapplication.NewDiagnosisSummaryService(queryService, diagnosisProvider, nil)
	if err != nil {
		return err
	}
	controlService, err := openControlService(alertReader)
	if err != nil {
		return err
	}
	webRoot := strings.TrimSpace(os.Getenv("MONITOR_WEB_ROOT"))
	if webRoot == "" {
		if info, statErr := os.Stat("/app/web"); statErr == nil && info.IsDir() {
			webRoot = "/app/web"
		}
	}
	var operatorService *monitoringapplication.OperatorService
	var traceCurationService *monitoringapplication.TraceCurationService
	var operatorDB *sql.DB
	if !allowLocalRead {
		operatorService, traceCurationService, operatorDB, err = openOperatorServices(lifecycle, alertReader, alertmanagerClient, traceReader)
		if err != nil {
			return err
		}
		defer func() { runErr = errors.Join(runErr, operatorDB.Close()) }()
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
		Queries: queryService, DiagnosisSummaries: diagnosisSummaries, Controls: controlService, Operators: operatorService, TraceCuration: traceCurationService, WebRoot: webRoot,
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

func openDiagnosisInferenceProvider() (monitoringapplication.DiagnosisInferenceProvider, error) {
	endpoint := strings.TrimSpace(os.Getenv("MONITOR_AI_DIAGNOSIS_ENDPOINT"))
	model := strings.TrimSpace(os.Getenv("MONITOR_AI_DIAGNOSIS_MODEL"))
	credentialFile := strings.TrimSpace(os.Getenv("MONITOR_AI_DIAGNOSIS_API_KEY_FILE"))
	configured := 0
	for _, value := range []string{endpoint, model, credentialFile} {
		if value != "" {
			configured++
		}
	}
	if configured == 0 {
		return nil, nil
	}
	if configured != 3 {
		return nil, errors.New("MONITOR_AI_DIAGNOSIS_ENDPOINT, MONITOR_AI_DIAGNOSIS_MODEL and MONITOR_AI_DIAGNOSIS_API_KEY_FILE must be configured together")
	}
	credential, err := readDiagnosisCredential(credentialFile)
	if err != nil {
		return nil, err
	}
	return inference.NewClient(inference.Config{Endpoint: endpoint, Model: model, APIKey: credential})
}

func readDiagnosisCredential(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("AI diagnosis credential file path must be absolute")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("open AI diagnosis credential file")
	}
	defer file.Close()
	payload, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil {
		return nil, errors.New("read AI diagnosis credential file")
	}
	if len(payload) == 0 || len(payload) > 4096 {
		return nil, errors.New("AI diagnosis credential file must contain 1..4096 bytes")
	}
	return payload, nil
}

func openQueryService(metrics *selfmetrics.Collector) (*monitoringapplication.QueryService, monitoringapplication.AlertReader, monitoringapplication.TraceReader, *alertmanager.Client, error) {
	prometheusClient, err := prometheus.NewClient(prometheus.Config{Endpoint: firstNonEmpty(os.Getenv("PROMETHEUS_ORIGIN"), "http://127.0.0.1:9090")})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	alertmanagerClient, err := alertmanager.NewClient(alertmanager.Config{Endpoint: firstNonEmpty(os.Getenv("ALERTMANAGER_ORIGIN"), "http://127.0.0.1:9093")})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	tempoClient, err := tempo.NewClient(tempo.Config{Endpoint: firstNonEmpty(os.Getenv("TEMPO_ORIGIN"), "http://127.0.0.1:3200")})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	lokiClient, err := loki.NewClient(loki.Config{
		Endpoint: firstNonEmpty(os.Getenv("LOKI_ORIGIN"), "http://127.0.0.1:3100"),
		Tenant:   firstNonEmpty(os.Getenv("LOKI_TENANT"), "runtime|critical"),
	})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	organization, err := strconv.Atoi(firstNonEmpty(os.Getenv("GRAFANA_ORG_ID"), "1"))
	if err != nil || organization <= 0 {
		return nil, nil, nil, nil, errors.New("GRAFANA_ORG_ID must be a positive integer")
	}
	links, err := grafana.NewLinkBuilder(grafana.Config{
		PublicURL: firstNonEmpty(os.Getenv("GRAFANA_PUBLIC_URL"), "http://127.0.0.1:3300"),
		TempoUID:  firstNonEmpty(os.Getenv("GRAFANA_TEMPO_UID"), "tempo"), Organization: organization,
	})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	alertReader := metrics.AlertReader(alertmanagerClient)
	traceReader := metrics.TraceReader(tempoClient)
	queries, err := monitoringapplication.NewQueryService(monitoringapplication.QueryDependencies{
		Metrics: metrics.MetricReader(prometheusClient), Alerts: alertReader,
		Traces: traceReader, Logs: metrics.LogReader(lokiClient), Links: links,
	})
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return queries, alertReader, traceReader, alertmanagerClient, nil
}

func openOperatorServices(ctx context.Context, alerts monitoringapplication.AlertReader, silences monitoringapplication.MaintenanceSilencer, traces monitoringapplication.TraceReader) (*monitoringapplication.OperatorService, *monitoringapplication.TraceCurationService, *sql.DB, error) {
	databasePath := strings.TrimSpace(os.Getenv("MONITOR_DATABASE_PATH"))
	if databasePath == "" || !filepath.IsAbs(databasePath) {
		return nil, nil, nil, errors.New("MONITOR_DATABASE_PATH must be an absolute path in authenticated mode")
	}
	parent := filepath.Dir(databasePath)
	if info, err := os.Stat(parent); err != nil || !info.IsDir() {
		return nil, nil, nil, errors.New("MONITOR_DATABASE_PATH parent directory is unavailable")
	}
	dsn := (&url.URL{Scheme: "file", Path: databasePath}).String() + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)"
	database, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, nil, nil, errors.New("open Monitor operator state database")
	}
	database.SetMaxOpenConns(1)
	database.SetMaxIdleConns(1)
	closeOnFailure := func(failure error) (*monitoringapplication.OperatorService, *monitoringapplication.TraceCurationService, *sql.DB, error) {
		return nil, nil, nil, errors.Join(failure, database.Close())
	}
	if err = database.PingContext(ctx); err != nil {
		return closeOnFailure(errors.New("connect Monitor operator state database"))
	}
	if err = os.Chmod(databasePath, 0o600); err != nil {
		return closeOnFailure(errors.New("secure Monitor operator state database"))
	}
	repository, err := operatorstate.New(database)
	if err != nil {
		return closeOnFailure(err)
	}
	if err = repository.Initialize(ctx); err != nil {
		return closeOnFailure(err)
	}
	service, err := monitoringapplication.NewOperatorService(repository, alerts, silences, nil)
	if err != nil {
		return closeOnFailure(err)
	}
	curation, err := monitoringapplication.NewTraceCurationService(repository, traces, nil)
	if err != nil {
		return closeOnFailure(err)
	}
	return service, curation, database, nil
}

func openControlService(alerts monitoringapplication.AlertReader) (*monitoringapplication.ControlService, error) {
	endpoint := strings.TrimSpace(os.Getenv("MONITOR_CONTROL_ORIGIN"))
	keyFile := strings.TrimSpace(os.Getenv("MONITOR_CONTROL_VERIFICATION_KEY_FILE"))
	if endpoint == "" && keyFile == "" {
		return nil, nil
	}
	if endpoint == "" || keyFile == "" {
		return nil, errors.New("MONITOR_CONTROL_ORIGIN and MONITOR_CONTROL_VERIFICATION_KEY_FILE must be configured together")
	}
	target, err := controltarget.NewClient(controltarget.Config{Endpoint: endpoint})
	if err != nil {
		return nil, err
	}
	key, err := readControlVerificationKey(keyFile)
	if err != nil {
		return nil, err
	}
	return monitoringapplication.NewControlService(target, alerts, key, nil)
}

func readControlVerificationKey(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("open Monitor control verification key file")
	}
	defer file.Close()
	payload, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil {
		return nil, errors.New("read Monitor control verification key file")
	}
	if len(payload) > 4096 {
		return nil, errors.New("Monitor control verification key file is too large")
	}
	return payload, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
