package module

import (
	"context"
	"testing"
	"time"

	"github.com/domainry/domainry-foundation/modulehttp"
	monitoringsdk "github.com/domainry/domainry-monitoring-sdk"
	"github.com/domainry/domainry-monitoring-sdk/contract"
	"github.com/domainry/domainry-monitoring-sdk/modulehost"
)

type hostStub struct{ provider modulehost.Provider }

func (host hostStub) Identity() contract.Identity {
	return contract.Identity{InstallationID: "installation", DeploymentID: "deployment", ServiceName: "runtime", ServiceVersion: "test"}
}

func (host hostStub) Providers() []modulehost.Provider { return []modulehost.Provider{host.provider} }

func (host hostStub) ResolveTraceDetail(context.Context, contract.TraceDetailRequest, contract.TraceDetailPrincipal) (contract.TraceDetail, error) {
	return contract.TraceDetail{}, contract.NewTraceDetailError(contract.TraceDetailErrorNotFound, nil)
}

func (host hostStub) ExecuteControl(context.Context, contract.ControlRequest, contract.ControlPrincipal, string) (contract.ControlReceipt, error) {
	return contract.ControlReceipt{}, contract.NewControlError(contract.ControlErrorNotFound, nil)
}

type providerStub struct {
	descriptor contract.OwnerDescriptor
	at         time.Time
}

func (provider providerStub) Descriptor() contract.OwnerDescriptor { return provider.descriptor }

func (provider providerStub) Observe(context.Context) (contract.OwnerObservation, error) {
	return contract.OwnerObservation{
		Descriptor: provider.descriptor,
		ObservedAt: provider.at,
		Status:     contract.OwnerStatusHealthy,
		Capacities: []contract.CapacityObservation{{
			Key: "runtime.http_in_flight", Owner: "runtime", ResourceKind: "concurrency",
			Meta:    contract.AvailableMeta(provider.at, "runtime_counter", "count", 0),
			Current: contract.Number(2), ConfiguredLimit: contract.Number(10), State: contract.CapacityStateNormal, ThresholdProfile: "runtime.concurrency",
		}},
		Queues: []contract.QueueObservation{}, Dependencies: []contract.DependencyObservation{},
		SLOInputs: []contract.SLOInput{}, Controls: []contract.ControlDescriptor{},
	}, nil
}

func TestModuleCollectsTypedSnapshot(t *testing.T) {
	at := time.Now().UTC()
	descriptor := contract.SealOwnerDescriptor(contract.OwnerDescriptor{
		Owner: "runtime", Module: "runtime", Service: "runtime", Topology: "module", FreshnessSeconds: 60,
		CapacityKeys: []string{"runtime.http_in_flight"}, QueueKeys: []string{}, DependencyKeys: []string{}, SLOKeys: []string{}, ControlKeys: []string{},
	})
	binding, err := NewFactory(Options{}).OpenModule(t.Context(), monitoringsdk.ApplicationRef{RuntimeID: "runtime"}, hostStub{provider: providerStub{descriptor: descriptor, at: at}})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := binding.Snapshot(t.Context())
	if err != nil || snapshot.ContractVersion != contract.Version || len(snapshot.Owners) != 1 || len(snapshot.Owners[0].Capacities) != 1 {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
	provider, ok := binding.(modulehttp.Provider)
	if !ok || len(provider.HTTPAdapters()) != 1 {
		t.Fatalf("Monitoring HTTP adapters=%v", provider)
	}
	if err := modulehttp.ValidateAdapter(provider.HTTPAdapters()[0]); err != nil {
		t.Fatal(err)
	}
	if descriptor := binding.Descriptor(); len(descriptor.Capabilities) != 3 || descriptor.Capabilities[0] != monitoringsdk.CapabilityControl || descriptor.Capabilities[2] != monitoringsdk.CapabilityTraceDetail {
		t.Fatalf("Monitoring capabilities=%v", descriptor.Capabilities)
	}
}

func TestModuleRejectsMissingHost(t *testing.T) {
	if _, err := NewFactory(Options{}).OpenModule(t.Context(), monitoringsdk.ApplicationRef{RuntimeID: "runtime"}, nil); err == nil {
		t.Fatal("nil host accepted")
	}
}

func TestModuleRejectsHostWithoutSensitiveDetailBoundary(t *testing.T) {
	at := time.Now().UTC()
	descriptor := contract.SealOwnerDescriptor(contract.OwnerDescriptor{Owner: "runtime", Module: "runtime", Service: "runtime", Topology: "module", FreshnessSeconds: 60})
	plain := observationHost{provider: providerStub{descriptor: descriptor, at: at}}
	if _, err := NewFactory(Options{}).OpenModule(t.Context(), monitoringsdk.ApplicationRef{RuntimeID: "runtime"}, plain); err == nil {
		t.Fatal("host without trace detail boundary accepted")
	}
}

type observationHost struct{ provider modulehost.Provider }

func (host observationHost) Identity() contract.Identity {
	return contract.Identity{ServiceName: "runtime"}
}
func (host observationHost) Providers() []modulehost.Provider {
	return []modulehost.Provider{host.provider}
}
