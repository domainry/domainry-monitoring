package module

import (
	"context"

	"github.com/domainry/domainry-foundation/modulehttp"
	monitoringsdk "github.com/domainry/domainry-monitoring-sdk"
	"github.com/domainry/domainry-monitoring-sdk/contract"
	"github.com/domainry/domainry-monitoring-sdk/modulehost"
)

type binding struct {
	runtimeID string
	host      modulehost.Host
	adapters  []modulehttp.Adapter
}

func (*binding) Descriptor() monitoringsdk.Descriptor {
	return monitoringsdk.Descriptor{ProtocolVersion: monitoringsdk.ProtocolVersionV2, Mode: monitoringsdk.DeploymentModeModule, Capabilities: []string{monitoringsdk.CapabilitySnapshot}}
}

func (b *binding) Snapshot(ctx context.Context) (contract.ObservationEnvelope, error) {
	return modulehost.CollectSnapshot(ctx, b.runtimeID, b.host)
}

func (*binding) Close(context.Context) error { return nil }
func (b *binding) HTTPAdapters() []modulehttp.Adapter {
	return append([]modulehttp.Adapter(nil), b.adapters...)
}

var _ monitoringsdk.Binding = (*binding)(nil)
var _ modulehttp.Provider = (*binding)(nil)
