package saas

import (
	"testing"

	identitysdk "github.com/domainry/domainry-identity-sdk"
	monitoringapplication "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

func TestMonitoringIdentityCatalogDeclaresEveryExactPermission(t *testing.T) {
	definitions := MonitoringPermissionDefinitions()
	request, err := identitysdk.NewPermissionReconcileRequest(monitoringAuthorizationOwner, "", definitions)
	if err != nil {
		t.Fatal(err)
	}
	want := monitoringapplication.PermissionKeys()
	if len(request.Definitions) != len(want) {
		t.Fatalf("definitions=%d want=%d", len(request.Definitions), len(want))
	}
	found := map[string]bool{}
	for _, definition := range request.Definitions {
		found[definition.PermissionKey] = true
	}
	for _, permission := range want {
		if !found[permission] {
			t.Errorf("permission %q is missing", permission)
		}
	}
	catalog := monitoringRoleCatalog(definitions)
	if err = catalog.ValidateContract(); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Roles) != 2 || len(catalog.Roles[0].Permissions) != 6 || len(catalog.Roles[1].Permissions) != len(want) {
		t.Fatalf("roles=%+v", catalog.Roles)
	}
}
