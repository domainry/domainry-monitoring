package module

import (
	"context"
	"fmt"

	"github.com/domainry/domainry-foundation/modulehttp"
	monitoringsdk "github.com/domainry/domainry-monitoring-sdk"
	"github.com/domainry/domainry-monitoring-sdk/modulehost"
	monitoringhttp "github.com/domainry/domainry-monitoring/internal/transport/http/module"
)

type Options struct{}

func OptionsFromEnvironment() Options { return Options{} }

type Factory struct{ options Options }

func NewFactory(options Options) *Factory { return &Factory{options: options} }

func (*Factory) Open(context.Context, monitoringsdk.ApplicationRef) (monitoringsdk.Binding, error) {
	return nil, fmt.Errorf("Monitoring Module host is required")
}

func (*Factory) OpenModule(_ context.Context, application monitoringsdk.ApplicationRef, host modulehost.Host) (monitoringsdk.Binding, error) {
	if err := application.Validate(); err != nil {
		return nil, err
	}
	if host == nil {
		return nil, fmt.Errorf("Monitoring host is required")
	}
	detailHost, ok := host.(modulehost.TraceDetailHost)
	if !ok || detailHost == nil {
		return nil, fmt.Errorf("Monitoring trace detail host is required")
	}
	controlHost, ok := host.(modulehost.ControlHost)
	if !ok || controlHost == nil {
		return nil, fmt.Errorf("Monitoring control host is required")
	}
	result := &binding{runtimeID: application.RuntimeID, host: host, detailHost: detailHost, controlHost: controlHost}
	adapter, err := monitoringhttp.NewAdapter(result)
	if err != nil {
		return nil, err
	}
	result.adapters = []modulehttp.Adapter{adapter}
	return result, nil
}

var _ monitoringsdk.Factory = (*Factory)(nil)
var _ modulehost.Factory = (*Factory)(nil)
