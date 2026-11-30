package monitoring

import (
	"testing"
	"time"
)

func TestDiagnoseCapacityMakesCurrentLimitHeadroomAndETAExplicit(t *testing.T) {
	now := time.Date(2026, 11, 29, 16, 0, 0, 0, time.UTC)
	diagnosis := DiagnoseCapacity(now, CapacityEvidence{
		Key: "agent_workspace_queue", Owner: "agent", ResourceKind: "queue", Availability: SignalAvailable,
		ObservedAt: now, Freshness: time.Minute, Current: number(96), Limit: number(100), ArrivalRate: number(7), CompletionRate: number(5), Backlog: number(96),
	})
	if diagnosis.Severity != SeverityCritical || diagnosis.Code != "capacity.queue_not_converging" || diagnosis.Evidence.Headroom == nil || *diagnosis.Evidence.Headroom != 4 || diagnosis.Evidence.ExhaustionETASeconds == nil || *diagnosis.Evidence.ExhaustionETASeconds != 2 {
		t.Fatalf("diagnosis=%#v", diagnosis)
	}
}

func TestDiagnoseCapacityDoesNotTurnUnknownStaleOrUnboundedIntoHealthy(t *testing.T) {
	now := time.Date(2026, 11, 29, 16, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		evidence CapacityEvidence
		code     string
	}{
		"unknown": {evidence: CapacityEvidence{Availability: SignalUnknown}, code: "capacity.unknown"},
		"stale":   {evidence: CapacityEvidence{Availability: SignalAvailable, ObservedAt: now.Add(-2 * time.Minute), Freshness: time.Minute, Current: number(1), Limit: number(10)}, code: "capacity.stale"},
		"limit":   {evidence: CapacityEvidence{Availability: SignalAvailable, ObservedAt: now, Freshness: time.Minute, Current: number(1)}, code: "capacity.limit_unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			diagnosis := DiagnoseCapacity(now, test.evidence)
			if diagnosis.Severity != SeverityUnknown || diagnosis.Code != test.code {
				t.Fatalf("diagnosis=%#v", diagnosis)
			}
		})
	}
}

func TestDiagnoseCapacityComputesDrainETAForConvergingQueue(t *testing.T) {
	now := time.Now().UTC()
	diagnosis := DiagnoseCapacity(now, CapacityEvidence{
		Availability: SignalAvailable, ObservedAt: now, Freshness: time.Minute,
		Current: number(50), Limit: number(100), ArrivalRate: number(2), CompletionRate: number(7), Backlog: number(40),
	})
	if diagnosis.Severity != SeverityNormal || diagnosis.Evidence.DrainETASeconds == nil || *diagnosis.Evidence.DrainETASeconds != 8 {
		t.Fatalf("diagnosis=%#v", diagnosis)
	}
}

func TestDiagnoseCapacityWarnsWhenDatabaseWaitRisesBeforeSaturation(t *testing.T) {
	now := time.Now().UTC()
	diagnosis := DiagnoseCapacity(now, CapacityEvidence{
		Key: "db_pool", Owner: "identity", ResourceKind: "db_pool", Availability: SignalAvailable,
		ObservedAt: now, Freshness: time.Minute, Current: number(2), Limit: number(10), WaitRate: number(3), WaitTimeRateSeconds: number(.5),
	})
	if diagnosis.Severity != SeverityWarning || diagnosis.Code != "capacity.database_wait_rising" || diagnosis.Evidence.Headroom == nil || *diagnosis.Evidence.Headroom != 8 {
		t.Fatalf("diagnosis=%#v", diagnosis)
	}
}

func TestDiagnoseCapacityComputesStorageTimeToFullFromPositiveTrend(t *testing.T) {
	now := time.Now().UTC()
	for _, kind := range []string{"object_storage", "delivery_artifacts"} {
		diagnosis := DiagnoseCapacity(now, CapacityEvidence{
			Key: kind, Owner: "knowledge", ResourceKind: kind, Availability: SignalAvailable,
			ObservedAt: now, Freshness: time.Minute, Current: number(90), Limit: number(100), GrowthRate: number(2),
		})
		if diagnosis.Evidence.ExhaustionETASeconds == nil || *diagnosis.Evidence.ExhaustionETASeconds != 5 {
			t.Fatalf("kind=%s diagnosis=%#v", kind, diagnosis)
		}
	}
}
