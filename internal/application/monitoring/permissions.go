package monitoring

const (
	PermissionOverviewRead         = "monitoring.overview.read"
	PermissionCapacityRead         = "monitoring.capacity.read"
	PermissionAlertRead            = "monitoring.alert.read"
	PermissionAlertManage          = "monitoring.alert.manage"
	PermissionTraceRead            = "monitoring.trace.read"
	PermissionTraceFeedbackManage  = "monitoring.trace.feedback.manage"
	PermissionEvaluationCaseManage = "monitoring.evaluation.case.manage"
	PermissionLogRead              = "monitoring.log.read"
	PermissionPipelineRead         = "monitoring.pipeline.read"
	PermissionControlExecute       = "monitoring.control.execute"
)

func PermissionKeys() []string {
	return []string{
		PermissionOverviewRead,
		PermissionCapacityRead,
		PermissionAlertRead,
		PermissionAlertManage,
		PermissionTraceRead,
		PermissionTraceFeedbackManage,
		PermissionEvaluationCaseManage,
		PermissionLogRead,
		PermissionPipelineRead,
		PermissionControlExecute,
	}
}
