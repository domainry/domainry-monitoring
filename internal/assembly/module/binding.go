package module

import (
	"context"

	"github.com/domainry/domainry-foundation/modulehttp"
	monitoringsdk "github.com/domainry/domainry-monitoring-sdk"
	"github.com/domainry/domainry-monitoring-sdk/contract"
	"github.com/domainry/domainry-monitoring-sdk/modulehost"
)

type binding struct {
	runtimeID   string
	host        modulehost.Host
	detailHost  modulehost.TraceDetailHost
	controlHost modulehost.ControlHost
	adapters    []modulehttp.Adapter
}

func (*binding) Descriptor() monitoringsdk.Descriptor {
	return monitoringsdk.Descriptor{ProtocolVersion: monitoringsdk.ProtocolVersionV2, Mode: monitoringsdk.DeploymentModeModule, Capabilities: []string{monitoringsdk.CapabilityControl, monitoringsdk.CapabilitySnapshot, monitoringsdk.CapabilityTraceDetail}}
}

func (b *binding) ExecuteControl(ctx context.Context, request contract.ControlRequest, principal contract.ControlPrincipal, idempotencyKey string) (contract.ControlReceipt, error) {
	if b == nil || b.controlHost == nil {
		return contract.ControlReceipt{}, contract.NewControlError(contract.ControlErrorUnavailable, nil)
	}
	return b.controlHost.ExecuteControl(ctx, request, principal, idempotencyKey)
}

func (b *binding) Snapshot(ctx context.Context) (contract.ObservationEnvelope, error) {
	return modulehost.CollectSnapshot(ctx, b.runtimeID, b.host)
}

func (b *binding) ResolveTraceDetail(ctx context.Context, request contract.TraceDetailRequest, principal contract.TraceDetailPrincipal) (contract.TraceDetail, error) {
	if b == nil || b.detailHost == nil {
		return contract.TraceDetail{}, contract.NewTraceDetailError(contract.TraceDetailErrorUnavailable, nil)
	}
	return b.detailHost.ResolveTraceDetail(ctx, request, principal)
}

func (*binding) Close(context.Context) error { return nil }
func (b *binding) HTTPAdapters() []modulehttp.Adapter {
	return append([]modulehttp.Adapter(nil), b.adapters...)
}

var _ monitoringsdk.Binding = (*binding)(nil)
var _ modulehttp.Provider = (*binding)(nil)
