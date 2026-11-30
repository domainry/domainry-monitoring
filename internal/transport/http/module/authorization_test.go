package module

import (
	"strings"
	"testing"
	"time"

	identitysdk "github.com/domainry/domainry-identity-sdk"
	monitoringsdk "github.com/domainry/domainry-monitoring-sdk"
)

func TestSnapshotAcceptsOnlyExactPermissionWithAllDataScope(t *testing.T) {
	now := time.Date(2026, time.September, 3, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name               string
		functionPermission string
		dataPermission     string
		scope              identitysdk.DataScope
		want               bool
	}{
		{name: "exact all", functionPermission: monitoringsdk.ActionMonitoringSnapshotRead, dataPermission: monitoringsdk.ActionMonitoringSnapshotRead, scope: identitysdk.DataScopeAll, want: true},
		{name: "function only", functionPermission: monitoringsdk.ActionMonitoringSnapshotRead},
		{name: "data only", dataPermission: monitoringsdk.ActionMonitoringSnapshotRead, scope: identitysdk.DataScopeAll},
		{name: "different function key", functionPermission: "monitoring.snapshot.list", dataPermission: monitoringsdk.ActionMonitoringSnapshotRead, scope: identitysdk.DataScopeAll},
		{name: "different data key", functionPermission: monitoringsdk.ActionMonitoringSnapshotRead, dataPermission: "monitoring.snapshot.list", scope: identitysdk.DataScopeAll},
		{name: "owner cannot filter aggregate", functionPermission: monitoringsdk.ActionMonitoringSnapshotRead, dataPermission: monitoringsdk.ActionMonitoringSnapshotRead, scope: identitysdk.DataScopeOwner},
		{name: "org cannot filter aggregate", functionPermission: monitoringsdk.ActionMonitoringSnapshotRead, dataPermission: monitoringsdk.ActionMonitoringSnapshotRead, scope: identitysdk.DataScopeOrg},
		{name: "org child cannot filter aggregate", functionPermission: monitoringsdk.ActionMonitoringSnapshotRead, dataPermission: monitoringsdk.ActionMonitoringSnapshotRead, scope: identitysdk.DataScopeOrgChild},
		{name: "target org cannot filter aggregate", functionPermission: monitoringsdk.ActionMonitoringSnapshotRead, dataPermission: monitoringsdk.ActionMonitoringSnapshotRead, scope: identitysdk.DataScopeTargetOrg},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			principal := metricsPrincipal(now, test.functionPermission, test.dataPermission, test.scope)
			if got := hasUnrestrictedPermission(principal, monitoringsdk.ActionMonitoringSnapshotRead, now); got != test.want {
				t.Fatalf("hasUnrestrictedPermission()=%t want=%t", got, test.want)
			}
		})
	}
}

func TestSnapshotFailsClosedForUnusablePolicyState(t *testing.T) {
	now := time.Date(2026, time.September, 3, 0, 0, 0, 0, time.UTC)
	valid := metricsPrincipal(now, monitoringsdk.ActionMonitoringSnapshotRead, monitoringsdk.ActionMonitoringSnapshotRead, identitysdk.DataScopeAll)
	tests := []struct {
		name   string
		mutate func(*identitysdk.Principal)
	}{
		{name: "expired bundle", mutate: func(value *identitysdk.Principal) { value.AccessBundle.ExpiresAt = now }},
		{name: "workspace mismatch", mutate: func(value *identitysdk.Principal) { value.AccessBundle.Subject.WorkspaceID = "other-workspace" }},
		{name: "subject mismatch", mutate: func(value *identitysdk.Principal) { value.AccessBundle.Subject.SubjectID = "other-user" }},
		{name: "matching deny cannot be evaluated", mutate: func(value *identitysdk.Principal) {
			value.AccessBundle.DataPolicies = append(value.AccessBundle.DataPolicies, identitysdk.DataPolicy{
				Key: "deny-monitoring-owner", Resource: "monitoring.snapshot", Action: "read", Effect: identitysdk.EffectDeny,
				DataScopes: []identitysdk.DataScope{identitysdk.DataScopeOwner},
				Predicate:  identitysdk.Predicate{Fact: "owner_id", Operator: identitysdk.OperatorEqual, Value: "$subject.id"},
			})
		}},
		{name: "matching guardrail cannot be evaluated", mutate: func(value *identitysdk.Principal) {
			predicate := identitysdk.Predicate{Fact: "owner_id", Operator: identitysdk.OperatorEqual, Value: "$subject.id"}
			value.AccessBundle.Guardrails = append(value.AccessBundle.Guardrails, identitysdk.Guardrail{
				Key: "monitoring-owner-deny", Resource: "monitoring.snapshot", Action: "read", Effect: identitysdk.EffectDeny, Predicate: &predicate,
			})
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			principal := cloneMetricsPrincipal(valid)
			test.mutate(&principal)
			if hasUnrestrictedPermission(principal, monitoringsdk.ActionMonitoringSnapshotRead, now) {
				t.Fatal("unusable policy state authorized")
			}
		})
	}
}

func metricsPrincipal(now time.Time, functionPermission, dataPermission string, scope identitysdk.DataScope) identitysdk.Principal {
	bundle := identitysdk.AccessBundle{
		ContractVersion: identitysdk.CurrentPolicyBundleVersion, AuthorizationRevision: "monitoring-test-authorization",
		ExpiresAt: now.Add(time.Hour), Subject: identitysdk.Subject{WorkspaceID: "workspace", SubjectID: "user", OrgID: "org", OrgScopeIDs: []string{"org", "child"}, SupportOrgScopeIDs: []string{"support"}},
	}
	if resource, action, ok := permissionParts(functionPermission); ok {
		bundle.FunctionGrants = append(bundle.FunctionGrants, identitysdk.FunctionGrant{Resource: identitysdk.ResourceType(resource), Action: identitysdk.Action(action), Effect: identitysdk.EffectAllow})
	}
	if resource, action, ok := permissionParts(dataPermission); ok {
		policy := identitysdk.DataPolicy{Key: "data-" + strings.ReplaceAll(dataPermission, ".", "-"), Resource: identitysdk.ResourceType(resource), Action: identitysdk.Action(action), Effect: identitysdk.EffectAllow}
		if scope != "" {
			policy.DataScopes = []identitysdk.DataScope{scope}
			if scope != identitysdk.DataScopeAll {
				policy.Predicate = identitysdk.Predicate{Fact: "owner_id", Operator: identitysdk.OperatorEqual, Value: "$subject.id"}
			}
		}
		bundle.DataPolicies = append(bundle.DataPolicies, policy)
	}
	return identitysdk.Principal{ContractVersion: identitysdk.PrincipalContextContractVersion, Known: true, WorkspaceID: "workspace", UserID: "user", AccessBundle: &bundle}
}

func permissionParts(permission string) (string, string, bool) {
	permission = strings.TrimSpace(permission)
	separator := strings.LastIndexByte(permission, '.')
	if separator <= 0 || separator == len(permission)-1 {
		return "", "", false
	}
	return permission[:separator], permission[separator+1:], true
}

func cloneMetricsPrincipal(source identitysdk.Principal) identitysdk.Principal {
	clone := source
	bundle := *source.AccessBundle
	bundle.FunctionGrants = append([]identitysdk.FunctionGrant(nil), source.AccessBundle.FunctionGrants...)
	bundle.DataPolicies = append([]identitysdk.DataPolicy(nil), source.AccessBundle.DataPolicies...)
	bundle.Guardrails = append([]identitysdk.Guardrail(nil), source.AccessBundle.Guardrails...)
	clone.AccessBundle = &bundle
	return clone
}

func addUnrestrictedPermission(source identitysdk.Principal, permission string) identitysdk.Principal {
	result := cloneMetricsPrincipal(source)
	resource, action, ok := permissionParts(permission)
	if !ok {
		return result
	}
	result.AccessBundle.FunctionGrants = append(result.AccessBundle.FunctionGrants, identitysdk.FunctionGrant{Resource: identitysdk.ResourceType(resource), Action: identitysdk.Action(action), Effect: identitysdk.EffectAllow})
	result.AccessBundle.DataPolicies = append(result.AccessBundle.DataPolicies, identitysdk.DataPolicy{
		Key: "data-" + strings.ReplaceAll(permission, ".", "-"), Resource: identitysdk.ResourceType(resource), Action: identitysdk.Action(action), Effect: identitysdk.EffectAllow,
		DataScopes: []identitysdk.DataScope{identitysdk.DataScopeAll},
	})
	return result
}
