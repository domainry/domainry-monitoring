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
