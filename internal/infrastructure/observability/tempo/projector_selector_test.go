package tempo

import (
	"strings"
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

func TestTraceProjectorKeepsOnlyBoundedTopologyClassification(t *testing.T) {
	attributes := allowedAttributes([]keyValue{
		{Key: "domainry.span.kind", Value: anyValue{StringValue: "dependency"}},
		{Key: "domainry.dependency.kind", Value: anyValue{StringValue: "remote_sdk"}},
		{Key: "domainry.db.role", Value: anyValue{StringValue: "runtime"}},
		{Key: "domainry.library", Value: anyValue{StringValue: "foundation"}},
		{Key: "db.query.summary", Value: anyValue{StringValue: "SELECT secret FROM customer"}},
		{Key: "url.full", Value: anyValue{StringValue: "https://example.test/?token=secret"}},
	})
	if attributes["domainry.span.kind"] != "dependency" || attributes["domainry.dependency.kind"] != "remote_sdk" || attributes["domainry.db.role"] != "runtime" || attributes["domainry.library"] != "foundation" {
		t.Fatalf("topology classification=%v", attributes)
	}
	if _, ok := attributes["db.query.summary"]; ok {
		t.Fatalf("SQL text projected: %v", attributes)
	}
	if _, ok := attributes["url.full"]; ok {
		t.Fatalf("raw URL projected: %v", attributes)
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

func TestTraceDetailSelectorProjectsReportSnapshotWithoutSummary(t *testing.T) {
	attributes := allowedAttributes([]keyValue{
		{Key: "domainry.owner", Value: anyValue{StringValue: "report"}},
		{Key: "domainry.operation.key", Value: anyValue{StringValue: "report.snapshot.refresh"}},
		{Key: "domainry.span.kind", Value: anyValue{StringValue: "report"}},
		{Key: "domainry.execution_id", Value: anyValue{StringValue: "rptsnap-42"}},
		{Key: "domainry.content.reference", Value: anyValue{StringValue: "snapshot:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		{Key: "summary", Value: anyValue{StringValue: `{"password":"must-not-project"}`}},
		{Key: "idempotency_key", Value: anyValue{StringValue: "must-not-project"}},
	})
	selector := traceDetailSelector(attributes)
	if selector == nil || selector.Owner != "report" || selector.OwnerExecutionID != "rptsnap-42" || selector.OperationKey != "report.snapshot.refresh" || selector.SpanKind != "report" || selector.Attempt != nil || selector.Step != nil {
		t.Fatalf("selector=%+v", selector)
	}
	if _, projected := attributes["summary"]; projected {
		t.Fatalf("Report summary projected into trace attributes: %v", attributes)
	}
	if _, projected := attributes["idempotency_key"]; projected {
		t.Fatalf("Report idempotency key projected into trace attributes: %v", attributes)
	}
}

func TestTraceDetailSelectorProjectsNotificationWorkWithoutRecipientOrContent(t *testing.T) {
	for _, test := range []struct {
		name, executionID, reference, operation string
	}{
		{name: "inbox", executionID: "event-42", reference: "event:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", operation: "notification.inbox.materialize"},
		{name: "delivery", executionID: "delivery-42", reference: "delivery:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", operation: "notification.delivery.dispatch"},
	} {
		t.Run(test.name, func(t *testing.T) {
			attributes := allowedAttributes([]keyValue{
				{Key: "domainry.owner", Value: anyValue{StringValue: "notification"}},
				{Key: "domainry.operation.key", Value: anyValue{StringValue: test.operation}},
				{Key: "domainry.span.kind", Value: anyValue{StringValue: "notification"}},
				{Key: "domainry.execution_id", Value: anyValue{StringValue: test.executionID}},
				{Key: "domainry.content.reference", Value: anyValue{StringValue: test.reference}},
				{Key: "domainry.attempt", Value: anyValue{IntValue: []byte("2")}},
				{Key: "recipient_user_ids", Value: anyValue{StringValue: "recipient-secret"}},
				{Key: "variables", Value: anyValue{StringValue: `{"password":"variable-secret"}`}},
				{Key: "rendered_content", Value: anyValue{StringValue: "message-secret"}},
				{Key: "trace_context", Value: anyValue{StringValue: "trace-secret"}},
			})
			selector := traceDetailSelector(attributes)
			if selector == nil || selector.Owner != "notification" || selector.OwnerExecutionID != test.executionID || selector.ContentReference != test.reference || selector.OperationKey != test.operation || selector.SpanKind != "notification" || selector.Attempt == nil || *selector.Attempt != 2 {
				t.Fatalf("selector=%+v", selector)
			}
			for _, forbidden := range []string{"recipient_user_ids", "variables", "rendered_content", "trace_context"} {
				if _, projected := attributes[forbidden]; projected {
					t.Fatalf("Notification private field %q projected into trace attributes: %v", forbidden, attributes)
				}
			}
		})
	}
}

func TestTraceDetailSelectorProjectsIntegrationRunWithoutProviderStateOrConnection(t *testing.T) {
	for _, operation := range []string{"integration.provider.task", "integration.provider.commit", "integration.provider.stream"} {
		t.Run(operation, func(t *testing.T) {
			attributes := allowedAttributes([]keyValue{
				{Key: "domainry.owner", Value: anyValue{StringValue: "integration"}},
				{Key: "domainry.operation.key", Value: anyValue{StringValue: operation}},
				{Key: "domainry.span.kind", Value: anyValue{StringValue: "integration"}},
				{Key: "domainry.execution_id", Value: anyValue{StringValue: "integrationrun-42"}},
				{Key: "domainry.content.reference", Value: anyValue{StringValue: "run:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
				{Key: "domainry.attempt", Value: anyValue{IntValue: []byte("2")}},
				{Key: "payload_json", Value: anyValue{StringValue: `{"access_token":"provider-secret"}`}},
				{Key: "provider_state", Value: anyValue{StringValue: `{"cursor":"state-secret"}`}},
				{Key: "connection_key", Value: anyValue{StringValue: "connection-secret"}},
				{Key: "trace_context", Value: anyValue{StringValue: "trace-secret"}},
			})
			selector := traceDetailSelector(attributes)
			if selector == nil || selector.Owner != "integration" || selector.OwnerExecutionID != "integrationrun-42" || selector.ContentReference != "run:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || selector.OperationKey != operation || selector.SpanKind != "integration" || selector.Attempt == nil || *selector.Attempt != 2 {
				t.Fatalf("selector=%+v", selector)
			}
			for _, forbidden := range []string{"payload_json", "provider_state", "connection_key", "trace_context"} {
				if _, projected := attributes[forbidden]; projected {
					t.Fatalf("Integration private field %q projected into trace attributes: %v", forbidden, attributes)
				}
			}
		})
	}
}

func TestTraceDetailSelectorProjectsKnowledgePipelineWithoutDocumentOrPageContent(t *testing.T) {
	for _, test := range []struct {
		operation, executionID, reference string
	}{
		{operation: "knowledge.document.enqueue", executionID: "knowledgedocument-42", reference: "document:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{operation: "knowledge.document.process", executionID: "knowledgedocument-42", reference: "document:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{operation: "knowledge.page.projection.enqueue", executionID: "knowledgepage-42", reference: "page:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		{operation: "knowledge.page.projection.process", executionID: "knowledgepage-42", reference: "page:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
	} {
		t.Run(test.operation, func(t *testing.T) {
			values := []keyValue{
				{Key: "domainry.owner", Value: anyValue{StringValue: "knowledge"}},
				{Key: "domainry.operation.key", Value: anyValue{StringValue: test.operation}},
				{Key: "domainry.span.kind", Value: anyValue{StringValue: "knowledge"}},
				{Key: "domainry.execution_id", Value: anyValue{StringValue: test.executionID}},
				{Key: "domainry.content.reference", Value: anyValue{StringValue: test.reference}},
				{Key: "title", Value: anyValue{StringValue: "page-secret"}},
				{Key: "filename", Value: anyValue{StringValue: "document-secret"}},
				{Key: "content", Value: anyValue{StringValue: "body-secret"}},
				{Key: "provider_state", Value: anyValue{StringValue: "provider-secret"}},
				{Key: "trace_context", Value: anyValue{StringValue: "trace-secret"}},
			}
			if strings.HasSuffix(test.operation, ".process") {
				values = append(values, keyValue{Key: "domainry.attempt", Value: anyValue{IntValue: []byte("2")}})
			}
			attributes := allowedAttributes(values)
			selector := traceDetailSelector(attributes)
			if selector == nil || selector.Owner != "knowledge" || selector.OwnerExecutionID != test.executionID || selector.ContentReference != test.reference || selector.OperationKey != test.operation || selector.SpanKind != "knowledge" {
				t.Fatalf("selector=%+v", selector)
			}
			if strings.HasSuffix(test.operation, ".process") && (selector.Attempt == nil || *selector.Attempt != 2) {
				t.Fatalf("process selector=%+v", selector)
			}
			for _, forbidden := range []string{"title", "filename", "content", "provider_state", "trace_context"} {
				if _, projected := attributes[forbidden]; projected {
					t.Fatalf("Knowledge private field %q projected into trace attributes: %v", forbidden, attributes)
				}
			}
		})
	}
}

func TestTraceDetailSelectorProjectsMetadataProjectionWithoutDefinitionContent(t *testing.T) {
	attributes := allowedAttributes([]keyValue{
		{Key: "domainry.owner", Value: anyValue{StringValue: "metadata"}},
		{Key: "domainry.module", Value: anyValue{StringValue: "metadata"}},
		{Key: "domainry.operation.key", Value: anyValue{StringValue: "metadata.projection.sync"}},
		{Key: "domainry.operation.kind", Value: anyValue{StringValue: "projection"}},
		{Key: "domainry.span.kind", Value: anyValue{StringValue: "metadata"}},
		{Key: "domainry.execution_id", Value: anyValue{StringValue: "metadataprojection_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		{Key: "domainry.content.reference", Value: anyValue{StringValue: "projection:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
		{Key: "source_id", Value: anyValue{StringValue: "source-secret"}},
		{Key: "definition_key", Value: anyValue{StringValue: "definition-secret"}},
		{Key: "name", Value: anyValue{StringValue: "name-secret"}},
		{Key: "payload_json", Value: anyValue{StringValue: `{"credential":"payload-secret"}`}},
		{Key: "localized_text", Value: anyValue{StringValue: "localized-secret"}},
	})
	selector := traceDetailSelector(attributes)
	if selector == nil || selector.Owner != "metadata" || selector.OwnerExecutionID != "metadataprojection_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || selector.ContentReference != "projection:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || selector.OperationKey != "metadata.projection.sync" || selector.SpanKind != "metadata" || selector.Attempt != nil || selector.Step != nil {
		t.Fatalf("selector=%+v", selector)
	}
	for _, forbidden := range []string{"source_id", "definition_key", "name", "payload_json", "localized_text"} {
		if _, projected := attributes[forbidden]; projected {
			t.Fatalf("Metadata private field %q projected into trace attributes: %v", forbidden, attributes)
		}
	}
}

func TestTraceDetailSelectorProjectsAuditEventWithoutAuditContent(t *testing.T) {
	for _, operation := range []string{"audit.event.append", "audit.event.stage"} {
		t.Run(operation, func(t *testing.T) {
			attributes := allowedAttributes([]keyValue{
				{Key: "domainry.owner", Value: anyValue{StringValue: "audit"}},
				{Key: "domainry.module", Value: anyValue{StringValue: "audit"}},
				{Key: "domainry.operation.key", Value: anyValue{StringValue: operation}},
				{Key: "domainry.operation.kind", Value: anyValue{StringValue: "append"}},
				{Key: "domainry.span.kind", Value: anyValue{StringValue: "audit"}},
				{Key: "domainry.execution_id", Value: anyValue{StringValue: "audevt_0123456789abcdef0123456789abcdef"}},
				{Key: "domainry.content.reference", Value: anyValue{StringValue: "event:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
				{Key: "workspace_id", Value: anyValue{StringValue: "workspace-secret"}},
				{Key: "actor_id", Value: anyValue{StringValue: "actor-secret"}},
				{Key: "record_id", Value: anyValue{StringValue: "record-secret"}},
				{Key: "summary", Value: anyValue{StringValue: "summary-secret"}},
				{Key: "metadata_json", Value: anyValue{StringValue: `{"credential":"metadata-secret"}`}},
				{Key: "before_json", Value: anyValue{StringValue: "before-secret"}},
				{Key: "after_json", Value: anyValue{StringValue: "after-secret"}},
			})
			selector := traceDetailSelector(attributes)
			if selector == nil || selector.Owner != "audit" || selector.OwnerExecutionID != "audevt_0123456789abcdef0123456789abcdef" || selector.ContentReference != "event:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || selector.OperationKey != operation || selector.SpanKind != "audit" || selector.Attempt != nil || selector.Step != nil {
				t.Fatalf("selector=%+v", selector)
			}
			for _, forbidden := range []string{"workspace_id", "actor_id", "record_id", "summary", "metadata_json", "before_json", "after_json"} {
				if _, projected := attributes[forbidden]; projected {
					t.Fatalf("Audit private field %q projected into trace attributes: %v", forbidden, attributes)
				}
			}
		})
	}
}

func TestTraceDetailSelectorProjectsLifecycleCleanupWithoutGovernanceContent(t *testing.T) {
	for _, operation := range []string{"lifecycle.cleanup.enqueue", "lifecycle.cleanup.process"} {
		t.Run(operation, func(t *testing.T) {
			values := []keyValue{
				{Key: "domainry.owner", Value: anyValue{StringValue: "lifecycle"}},
				{Key: "domainry.module", Value: anyValue{StringValue: "lifecycle"}},
				{Key: "domainry.operation.key", Value: anyValue{StringValue: operation}},
				{Key: "domainry.operation.kind", Value: anyValue{StringValue: "execute"}},
				{Key: "domainry.span.kind", Value: anyValue{StringValue: "lifecycle"}},
				{Key: "domainry.execution_id", Value: anyValue{StringValue: "cleanup_0123456789abcdef0123456789abcdef"}},
				{Key: "domainry.content.reference", Value: anyValue{StringValue: "cleanup:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
				{Key: "workspace_id", Value: anyValue{StringValue: "workspace-secret"}},
				{Key: "requested_by", Value: anyValue{StringValue: "actor-secret"}},
				{Key: "owner_org_id", Value: anyValue{StringValue: "org-secret"}},
				{Key: "policy_key", Value: anyValue{StringValue: "policy-secret"}},
				{Key: "reason", Value: anyValue{StringValue: "reason-secret"}},
				{Key: "checkpoint_value", Value: anyValue{StringValue: "checkpoint-secret"}},
				{Key: "last_error", Value: anyValue{StringValue: "error-secret"}},
				{Key: "trace_context", Value: anyValue{StringValue: "trace-secret"}},
				{Key: "lease_owner", Value: anyValue{StringValue: "worker-secret"}},
			}
			if strings.HasSuffix(operation, ".process") {
				values = append(values, keyValue{Key: "domainry.attempt", Value: anyValue{IntValue: []byte("3")}})
			}
			attributes := allowedAttributes(values)
			selector := traceDetailSelector(attributes)
			if selector == nil || selector.Owner != "lifecycle" || selector.OwnerExecutionID != "cleanup_0123456789abcdef0123456789abcdef" || selector.ContentReference != "cleanup:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || selector.OperationKey != operation || selector.SpanKind != "lifecycle" || selector.Step != nil {
				t.Fatalf("selector=%+v", selector)
			}
			if strings.HasSuffix(operation, ".process") {
				if selector.Attempt == nil || *selector.Attempt != 3 {
					t.Fatalf("process selector=%+v", selector)
				}
			} else if selector.Attempt != nil {
				t.Fatalf("enqueue selector=%+v", selector)
			}
			for _, forbidden := range []string{"workspace_id", "requested_by", "owner_org_id", "policy_key", "reason", "checkpoint_value", "last_error", "trace_context", "lease_owner"} {
				if _, projected := attributes[forbidden]; projected {
					t.Fatalf("Lifecycle private field %q projected into trace attributes: %v", forbidden, attributes)
				}
			}
		})
	}
}

func TestTraceDetailSelectorProjectsIdentityPermissionSnapshotWithoutAuthorizationContent(t *testing.T) {
	for _, operation := range []string{"identity.permission.reconcile", "identity.permission.reconcile.stage"} {
		t.Run(operation, func(t *testing.T) {
			attributes := allowedAttributes([]keyValue{
				{Key: "domainry.owner", Value: anyValue{StringValue: "identity"}},
				{Key: "domainry.module", Value: anyValue{StringValue: "identity"}},
				{Key: "domainry.operation.key", Value: anyValue{StringValue: operation}},
				{Key: "domainry.operation.kind", Value: anyValue{StringValue: "reconcile"}},
				{Key: "domainry.span.kind", Value: anyValue{StringValue: "identity"}},
				{Key: "domainry.execution_id", Value: anyValue{StringValue: "identitypermission_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
				{Key: "domainry.content.reference", Value: anyValue{StringValue: "permission_snapshot:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
				{Key: "source_owner", Value: anyValue{StringValue: "application-secret"}},
				{Key: "permission_key", Value: anyValue{StringValue: "private.permission"}},
				{Key: "definition_hash", Value: anyValue{StringValue: "definition-secret"}},
				{Key: "label", Value: anyValue{StringValue: "label-secret"}},
				{Key: "i18n_json", Value: anyValue{StringValue: `{"en":{"label":"localized-secret"}}`}},
				{Key: "object_key", Value: anyValue{StringValue: "object-secret"}},
			})
			selector := traceDetailSelector(attributes)
			if selector == nil || selector.Owner != "identity" || selector.OwnerExecutionID != "identitypermission_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || selector.ContentReference != "permission_snapshot:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || selector.OperationKey != operation || selector.SpanKind != "identity" || selector.Attempt != nil || selector.Step != nil {
				t.Fatalf("selector=%+v", selector)
			}
			for _, forbidden := range []string{"source_owner", "permission_key", "definition_hash", "label", "i18n_json", "object_key"} {
				if _, projected := attributes[forbidden]; projected {
					t.Fatalf("Identity private field %q projected into trace attributes: %v", forbidden, attributes)
				}
			}
		})
	}
}

func TestTraceDetailSelectorProjectsPlaneDeliveryWithoutManifestOrArtifactIdentity(t *testing.T) {
	attributes := allowedAttributes([]keyValue{
		{Key: "domainry.owner", Value: anyValue{StringValue: "plane"}},
		{Key: "domainry.module", Value: anyValue{StringValue: "plane"}},
		{Key: "domainry.operation.key", Value: anyValue{StringValue: "plane.application_delivery.resolve"}},
		{Key: "domainry.operation.kind", Value: anyValue{StringValue: "resolve"}},
		{Key: "domainry.span.kind", Value: anyValue{StringValue: "plane"}},
		{Key: "domainry.execution_id", Value: anyValue{StringValue: "planedelivery_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		{Key: "domainry.content.reference", Value: anyValue{StringValue: "delivery_manifest:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
		{Key: "go_modules", Value: anyValue{StringValue: `{"github.com/private/secret":"v1.0.0"}`}},
		{Key: "artifact_filename", Value: anyValue{StringValue: "private-artifact.tar.gz"}},
		{Key: "artifact_path", Value: anyValue{StringValue: "/private/releases/private-artifact.tar.gz"}},
		{Key: "artifact_sha256", Value: anyValue{StringValue: "artifact-secret"}},
		{Key: "manifest_json", Value: anyValue{StringValue: `{"credential":"manifest-secret"}`}},
		{Key: "workspace_id", Value: anyValue{StringValue: "workspace-secret"}},
		{Key: "access_token", Value: anyValue{StringValue: "token-secret"}},
	})
	selector := traceDetailSelector(attributes)
	if selector == nil || selector.Owner != "plane" || selector.OwnerExecutionID != "planedelivery_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || selector.ContentReference != "delivery_manifest:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || selector.OperationKey != "plane.application_delivery.resolve" || selector.SpanKind != "plane" || selector.Attempt != nil || selector.Step != nil {
		t.Fatalf("selector=%+v", selector)
	}
	for _, forbidden := range []string{"go_modules", "artifact_filename", "artifact_path", "artifact_sha256", "manifest_json", "workspace_id", "access_token"} {
		if _, projected := attributes[forbidden]; projected {
			t.Fatalf("Plane private field %q projected into trace attributes: %v", forbidden, attributes)
		}
	}
}

func TestTraceDetailSelectorProjectsDeliveryCommandWithoutCustomerOrIdempotencyContent(t *testing.T) {
	attributes := allowedAttributes([]keyValue{
		{Key: "domainry.owner", Value: anyValue{StringValue: "delivery"}},
		{Key: "domainry.module", Value: anyValue{StringValue: "delivery"}},
		{Key: "domainry.operation.key", Value: anyValue{StringValue: "delivery.command.execute"}},
		{Key: "domainry.operation.kind", Value: anyValue{StringValue: "command"}},
		{Key: "domainry.span.kind", Value: anyValue{StringValue: "delivery"}},
		{Key: "domainry.execution_id", Value: anyValue{StringValue: "op_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		{Key: "domainry.content.reference", Value: anyValue{StringValue: "delivery_operation:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
		{Key: "workspace_id", Value: anyValue{StringValue: "workspace-secret"}},
		{Key: "resource_id", Value: anyValue{StringValue: "product-secret"}},
		{Key: "client_id", Value: anyValue{StringValue: "idempotency-secret"}},
		{Key: "request_fingerprint", Value: anyValue{StringValue: "fingerprint-secret"}},
		{Key: "requested_by", Value: anyValue{StringValue: "actor-secret"}},
		{Key: "request_payload", Value: anyValue{StringValue: `{"credential":"request-secret"}`}},
		{Key: "result_json", Value: anyValue{StringValue: `{"customer":"result-secret"}`}},
	})
	selector := traceDetailSelector(attributes)
	if selector == nil || selector.Owner != "delivery" || selector.OwnerExecutionID != "op_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || selector.ContentReference != "delivery_operation:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || selector.OperationKey != "delivery.command.execute" || selector.SpanKind != "delivery" || selector.Attempt != nil || selector.Step != nil {
		t.Fatalf("selector=%+v", selector)
	}
	for _, forbidden := range []string{"workspace_id", "resource_id", "client_id", "request_fingerprint", "requested_by", "request_payload", "result_json"} {
		if _, projected := attributes[forbidden]; projected {
			t.Fatalf("Delivery private field %q projected into trace attributes: %v", forbidden, attributes)
		}
	}
}

func TestTraceDetailSelectorProjectsRuntimePublicationWithoutMessageOrDestinationContent(t *testing.T) {
	attributes := allowedAttributes([]keyValue{
		{Key: "domainry.owner", Value: anyValue{StringValue: "runtime"}},
		{Key: "domainry.module", Value: anyValue{StringValue: "runtime"}},
		{Key: "domainry.operation.key", Value: anyValue{StringValue: "runtime.publication.execute"}},
		{Key: "domainry.operation.kind", Value: anyValue{StringValue: "publication"}},
		{Key: "domainry.span.kind", Value: anyValue{StringValue: "runtime"}},
		{Key: "domainry.execution_id", Value: anyValue{StringValue: "rtpub_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		{Key: "domainry.content.reference", Value: anyValue{StringValue: "runtime_publication:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
		{Key: "domainry.attempt", Value: anyValue{IntValue: []byte("3")}},
		{Key: "workspace_id", Value: anyValue{StringValue: "workspace-secret"}},
		{Key: "message_id", Value: anyValue{StringValue: "message-secret"}},
		{Key: "connector_key", Value: anyValue{StringValue: "connector-secret"}},
		{Key: "connection_key", Value: anyValue{StringValue: "connection-secret"}},
		{Key: "operation", Value: anyValue{StringValue: "operation-secret"}},
		{Key: "payload_json", Value: anyValue{StringValue: `{"credential":"payload-secret"}`}},
		{Key: "dedup_key", Value: anyValue{StringValue: "dedup-secret"}},
		{Key: "response_ref", Value: anyValue{StringValue: "receipt-secret"}},
		{Key: "lease_owner", Value: anyValue{StringValue: "lease-secret"}},
	})
	selector := traceDetailSelector(attributes)
	if selector == nil || selector.Owner != "runtime" || selector.OwnerExecutionID != "rtpub_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || selector.ContentReference != "runtime_publication:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || selector.OperationKey != "runtime.publication.execute" || selector.SpanKind != "runtime" || selector.Attempt == nil || *selector.Attempt != 3 || selector.Step != nil {
		t.Fatalf("selector=%+v", selector)
	}
	for _, forbidden := range []string{"workspace_id", "message_id", "connector_key", "connection_key", "operation", "payload_json", "dedup_key", "response_ref", "lease_owner"} {
		if _, projected := attributes[forbidden]; projected {
			t.Fatalf("Runtime private field %q projected into trace attributes: %v", forbidden, attributes)
		}
	}
}

func TestTraceDetailSelectorProjectsIMMessageWithoutConversationContent(t *testing.T) {
	attributes := allowedAttributes([]keyValue{
		{Key: "domainry.owner", Value: anyValue{StringValue: "im"}},
		{Key: "domainry.module", Value: anyValue{StringValue: "im"}},
		{Key: "domainry.operation.key", Value: anyValue{StringValue: "im.message.append"}},
		{Key: "domainry.operation.kind", Value: anyValue{StringValue: "message"}},
		{Key: "domainry.span.kind", Value: anyValue{StringValue: "im"}},
		{Key: "domainry.execution_id", Value: anyValue{StringValue: "immsg_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		{Key: "domainry.content.reference", Value: anyValue{StringValue: "im_message:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
		{Key: "workspace_id", Value: anyValue{StringValue: "workspace-secret"}},
		{Key: "subject_id", Value: anyValue{StringValue: "subject-secret"}},
		{Key: "thread_id", Value: anyValue{StringValue: "thread-secret"}},
		{Key: "client_message_id", Value: anyValue{StringValue: "idempotency-secret"}},
		{Key: "body_text", Value: anyValue{StringValue: "message-secret"}},
		{Key: "payload_json", Value: anyValue{StringValue: `{"credential":"payload-secret"}`}},
		{Key: "content_type", Value: anyValue{StringValue: "application/vnd.secret+json"}},
		{Key: "tag", Value: anyValue{StringValue: "tag-secret"}},
		{Key: "file_id", Value: anyValue{StringValue: "file-secret"}},
	})
	selector := traceDetailSelector(attributes)
	if selector == nil || selector.Owner != "im" || selector.OwnerExecutionID != "immsg_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || selector.ContentReference != "im_message:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || selector.OperationKey != "im.message.append" || selector.SpanKind != "im" || selector.Attempt != nil || selector.Step != nil {
		t.Fatalf("selector=%+v", selector)
	}
	for _, forbidden := range []string{"workspace_id", "subject_id", "thread_id", "client_message_id", "body_text", "payload_json", "content_type", "tag", "file_id"} {
		if _, projected := attributes[forbidden]; projected {
			t.Fatalf("IM private field %q projected into trace attributes: %v", forbidden, attributes)
		}
	}
}

func TestTraceDetailSelectorProjectsEvaluationAttemptWithoutBenchmarkContent(t *testing.T) {
	attributes := allowedAttributes([]keyValue{
		{Key: "domainry.owner", Value: anyValue{StringValue: "evaluation"}},
		{Key: "domainry.module", Value: anyValue{StringValue: "evaluation"}},
		{Key: "domainry.operation.key", Value: anyValue{StringValue: "evaluation.attempt"}},
		{Key: "domainry.operation.kind", Value: anyValue{StringValue: "control"}},
		{Key: "domainry.span.kind", Value: anyValue{StringValue: "evaluation"}},
		{Key: "domainry.execution_id", Value: anyValue{StringValue: "evaluationattempt_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		{Key: "domainry.content.reference", Value: anyValue{StringValue: "evaluation_attempt:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
		{Key: "domainry.attempt", Value: anyValue{IntValue: []byte("3")}},
		{Key: "case_id", Value: anyValue{StringValue: "case-secret"}},
		{Key: "agent_id", Value: anyValue{StringValue: "agent-secret"}},
		{Key: "suite_id", Value: anyValue{StringValue: "suite-secret"}},
		{Key: "prompt", Value: anyValue{StringValue: "prompt-secret"}},
		{Key: "response", Value: anyValue{StringValue: "response-secret"}},
		{Key: "credential", Value: anyValue{StringValue: "credential-secret"}},
		{Key: "workspace_path", Value: anyValue{StringValue: "/private/workspace"}},
		{Key: "requirement_evidence", Value: anyValue{StringValue: "evidence-secret"}},
		{Key: "model_tape", Value: anyValue{StringValue: `{"response":"tape-secret"}`}},
	})
	selector := traceDetailSelector(attributes)
	if selector == nil || selector.Owner != "evaluation" || selector.OwnerExecutionID != "evaluationattempt_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || selector.ContentReference != "evaluation_attempt:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" || selector.OperationKey != "evaluation.attempt" || selector.SpanKind != "evaluation" || selector.Attempt == nil || *selector.Attempt != 3 || selector.Step != nil {
		t.Fatalf("selector=%+v", selector)
	}
	for _, forbidden := range []string{"case_id", "agent_id", "suite_id", "prompt", "response", "credential", "workspace_path", "requirement_evidence", "model_tape"} {
		if _, projected := attributes[forbidden]; projected {
			t.Fatalf("Evaluation private field %q projected into trace attributes: %v", forbidden, attributes)
		}
	}
}
