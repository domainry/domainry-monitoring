package saas

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	identitysdk "github.com/domainry/domainry-identity-sdk"
	identityprincipal "github.com/domainry/domainry-identity-sdk/authorization/principal"
	identityhttpmiddleware "github.com/domainry/domainry-identity-sdk/httpmiddleware"
	monitoringapplication "github.com/domainry/domainry-monitoring/internal/application/monitoring"
	monitoringhttp "github.com/domainry/domainry-monitoring/internal/transport/http/saas"
)

const monitoringAuthorizationOwner = "application:domainry-monitoring"

type IdentityBoundary struct {
	binding    identitysdk.Binding
	middleware *identityhttpmiddleware.Middleware
}

func OpenIdentityBoundary(ctx context.Context, factory identitysdk.Factory, application identitysdk.ApplicationRef) (_ *IdentityBoundary, resultErr error) {
	if factory == nil {
		return nil, errors.New("monitoring Identity factory is required")
	}
	if !application.WorkspaceID.Valid() || !application.ApplicationKey.Valid() {
		return nil, errors.New("monitoring Identity application scope is invalid")
	}
	binding, err := factory.Open(ctx, application)
	if err != nil {
		return nil, fmt.Errorf("open monitoring Identity binding: %w", err)
	}
	defer func() {
		if resultErr != nil {
			resultErr = errors.Join(resultErr, binding.Close(context.Background()))
		}
	}()
	if _, err = binding.Applications().Register(ctx, identitysdk.ApplicationRegistration{Application: application}); err != nil {
		return nil, fmt.Errorf("register monitoring Identity application: %w", err)
	}
	if err = reconcileMonitoringPermissions(ctx, binding); err != nil {
		return nil, err
	}
	authenticator, err := identityprincipal.NewAuthenticator(binding, identityprincipal.Options{})
	if err != nil {
		return nil, fmt.Errorf("assemble monitoring Identity authenticator: %w", err)
	}
	middleware, err := identityhttpmiddleware.New(
		authenticator,
		identityhttpmiddleware.WithBindingCredential(binding),
		identityhttpmiddleware.WithAuthorization(binding.Authorization()),
	)
	if err != nil {
		return nil, fmt.Errorf("assemble monitoring Identity middleware: %w", err)
	}
	return &IdentityBoundary{binding: binding, middleware: middleware}, nil
}

func (boundary *IdentityBoundary) ProductGuard() monitoringhttp.ProductGuard {
	return func(permission string, next http.Handler) http.Handler {
		if boundary == nil || boundary.middleware == nil {
			return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				http.Error(response, "Identity unavailable", http.StatusServiceUnavailable)
			})
		}
		protected := boundary.middleware.RequirePermission(permission, next)
		protected = boundary.middleware.RequirePasswordChanged(protected)
		return boundary.middleware.Authenticate(protected)
	}
}

func (boundary *IdentityBoundary) Close(ctx context.Context) error {
	if boundary == nil || boundary.binding == nil {
		return nil
	}
	return boundary.binding.Close(ctx)
}

func reconcileMonitoringPermissions(ctx context.Context, binding identitysdk.Binding) error {
	reader, ok := binding.Permissions().(identitysdk.PermissionSnapshotReader)
	if !ok {
		return errors.New("monitoring Identity permission snapshot reader is required")
	}
	snapshotRequest := identitysdk.PermissionSourceSnapshotRequest{SourceOwner: monitoringAuthorizationOwner}
	previous, err := reader.CurrentSourceSnapshot(ctx, snapshotRequest)
	if err != nil {
		return fmt.Errorf("read monitoring Identity permission snapshot: %w", err)
	}
	if err = previous.ValidateFor(snapshotRequest); err != nil {
		return fmt.Errorf("validate monitoring Identity permission snapshot: %w", err)
	}
	definitions := MonitoringPermissionDefinitions()
	request, err := identitysdk.NewPermissionReconcileRequest(monitoringAuthorizationOwner, previous.SnapshotHash, definitions)
	if err != nil {
		return fmt.Errorf("build monitoring Identity permissions: %w", err)
	}
	receipt, err := binding.Permissions().Reconcile(ctx, request)
	if err != nil {
		return fmt.Errorf("publish monitoring Identity permissions: %w", err)
	}
	if err = receipt.ValidateFor(request); err != nil {
		return fmt.Errorf("validate monitoring Identity permission receipt: %w", err)
	}
	publisher, ok := binding.(identitysdk.ProjectRoleCatalogPublisher)
	if !ok {
		return errors.New("monitoring Identity project role publisher is required")
	}
	if _, err = publisher.PublishProjectRoles(ctx, monitoringRoleCatalog(definitions)); err != nil {
		return fmt.Errorf("publish monitoring Identity roles: %w", err)
	}
	return nil
}

func MonitoringPermissionDefinitions() []identitysdk.PermissionDefinition {
	return []identitysdk.PermissionDefinition{
		monitoringPermission(monitoringapplication.PermissionOverviewRead, "overview", "read", "Overview", "Read", "Read monitoring overview"),
		monitoringPermission(monitoringapplication.PermissionCapacityRead, "capacity", "read", "Capacity", "Read", "Read capacity evidence"),
		monitoringPermission(monitoringapplication.PermissionAlertRead, "alert", "read", "Alerts", "Read", "Read active alerts"),
		monitoringPermission(monitoringapplication.PermissionAlertManage, "alert", "manage", "Alerts", "Manage", "Manage alerts and maintenance"),
		monitoringPermission(monitoringapplication.PermissionTraceRead, "trace", "read", "Traces", "Read", "Read trace evidence"),
		monitoringPermission(monitoringapplication.PermissionTraceFeedbackManage, "trace.feedback", "manage", "Trace feedback", "Manage", "Manage trace feedback"),
		monitoringPermission(monitoringapplication.PermissionEvaluationCaseManage, "evaluation.case", "manage", "Evaluation cases", "Manage", "Create evaluation cases from failed traces"),
		monitoringPermission(monitoringapplication.PermissionLogRead, "log", "read", "Logs", "Read", "Read redacted log evidence"),
		monitoringPermission(monitoringapplication.PermissionPipelineRead, "pipeline", "read", "Telemetry pipeline", "Read", "Read telemetry pipeline state"),
		monitoringPermission(monitoringapplication.PermissionControlExecute, "control", "execute", "Recovery controls", "Execute", "Execute approved recovery controls"),
	}
}

func monitoringPermission(permissionKey, resourceSuffix, operation, resourceLabel, operationLabel, label string) identitysdk.PermissionDefinition {
	resource := "monitoring." + resourceSuffix
	return identitysdk.PermissionDefinition{
		PermissionKey: permissionKey,
		ModuleKey:     "monitoring",
		GroupKey:      "monitoring",
		ResourceKey:   resource,
		OperationKey:  operation,
		Label:         label,
		Description:   label,
		Category:      "Enterprise monitoring",
		SourceKind:    "application_action",
		GrantMode:     "direct",
		ScopeKind:     "none",
		DefaultLocale: "en",
		I18n: identitysdk.PermissionLocalizedText{
			"en": {
				ModuleLabel: "Domainry Monitor", GroupLabel: "Enterprise monitoring",
				ResourceLabel: resourceLabel, OperationLabel: operationLabel, Label: label,
			},
		},
	}
}

func monitoringRoleCatalog(definitions []identitysdk.PermissionDefinition) identitysdk.ProjectRoleCatalog {
	readPermissions := map[string]bool{
		monitoringapplication.PermissionOverviewRead: true,
		monitoringapplication.PermissionCapacityRead: true,
		monitoringapplication.PermissionAlertRead:    true,
		monitoringapplication.PermissionTraceRead:    true,
		monitoringapplication.PermissionLogRead:      true,
		monitoringapplication.PermissionPipelineRead: true,
	}
	viewer := make([]identitysdk.ProjectRolePermission, 0, len(readPermissions))
	operator := make([]identitysdk.ProjectRolePermission, 0, len(definitions))
	for _, definition := range definitions {
		grant := identitysdk.ProjectRolePermission{PermissionKey: definition.PermissionKey, DataScope: identitysdk.DataScopeAll}
		operator = append(operator, grant)
		if readPermissions[definition.PermissionKey] {
			viewer = append(viewer, grant)
		}
	}
	return identitysdk.ProjectRoleCatalog{SourceOwner: monitoringAuthorizationOwner, Roles: []identitysdk.ProjectRoleDefinition{
		{Key: "monitoring_viewer", Name: "Monitoring viewer", Description: "Read enterprise monitoring evidence", Audience: "user", AssignmentMode: "manual", RiskLevel: "low", Permissions: viewer},
		{Key: "monitoring_operator", Name: "Monitoring operator", Description: "Diagnose incidents and execute approved recovery controls", Audience: "user", AssignmentMode: "manual", RiskLevel: "high", ConflictRoleKeys: []string{"monitoring_viewer"}, Permissions: operator},
	}}
}
