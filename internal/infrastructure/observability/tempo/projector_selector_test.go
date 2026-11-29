package tempo

import (
	"testing"

	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
)

func TestTraceDetailSelectorProjectsSchedulerConsumerWithoutBusinessPayload(t *testing.T) {
	selector := traceDetailSelector(map[string]any{
		"domainry.owner":             "scheduler",
		"domainry.operation.key":     "scheduler.run.dispatch",
		"domainry.span.kind":         "scheduler",
		"domainry.execution_id":      "run-42",
		"domainry.content.reference": "run:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"domainry.attempt":           int64(2),
		"payload":                    `{"password":"must-not-project"}`,
	})
	if selector == nil || selector.ContractVersion != monitoringcontract.TraceDetailContractVersion || selector.Owner != "scheduler" || selector.OwnerExecutionID != "run-42" || selector.OperationKey != "scheduler.run.dispatch" || selector.SpanKind != "scheduler" || selector.Attempt == nil || *selector.Attempt != 2 {
		t.Fatalf("selector=%+v", selector)
	}
	attributes := allowedAttributes([]keyValue{{Key: "payload", Value: anyValue{StringValue: "must-not-project"}}})
	if len(attributes) != 0 {
		t.Fatalf("business payload projected into trace attributes: %v", attributes)
	}
}

func TestTraceDetailSelectorProjectsDataExchangeJobWithoutProviderPayload(t *testing.T) {
	attributes := allowedAttributes([]keyValue{
		{Key: "domainry.owner", Value: anyValue{StringValue: "data_exchange"}},
		{Key: "domainry.operation.key", Value: anyValue{StringValue: "data_exchange.job.process"}},
		{Key: "domainry.span.kind", Value: anyValue{StringValue: "data_exchange"}},
		{Key: "domainry.execution_id", Value: anyValue{StringValue: "dexjob-42"}},
		{Key: "domainry.content.reference", Value: anyValue{StringValue: "job:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		{Key: "domainry.attempt", Value: anyValue{IntValue: []byte("2")}},
		{Key: "domainry.job.operation", Value: anyValue{StringValue: "export"}},
		{Key: "domainry.checkpoint", Value: anyValue{IntValue: []byte("50")}},
		{Key: "domainry.total", Value: anyValue{IntValue: []byte("100")}},
		{Key: "payload", Value: anyValue{StringValue: `{"password":"must-not-project"}`}},
	})
	selector := traceDetailSelector(attributes)
	if selector == nil || selector.ContractVersion != monitoringcontract.TraceDetailContractVersion || selector.Owner != "data_exchange" || selector.OwnerExecutionID != "dexjob-42" || selector.OperationKey != "data_exchange.job.process" || selector.SpanKind != "data_exchange" || selector.Attempt == nil || *selector.Attempt != 2 {
		t.Fatalf("selector=%+v", selector)
	}
	if attributes["domainry.job.operation"] != "export" || attributes["domainry.checkpoint"] != int64(50) || attributes["domainry.total"] != int64(100) {
		t.Fatalf("safe job evidence missing: %v", attributes)
	}
	if _, projected := attributes["payload"]; projected {
		t.Fatalf("provider payload projected into trace attributes: %v", attributes)
	}
}
