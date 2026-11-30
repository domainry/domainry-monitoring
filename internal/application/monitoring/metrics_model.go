package monitoring

import "time"

type MetricQueryKey string

const (
	MetricTargetHealth                MetricQueryKey = "target_health"
	MetricMonitoringBackendHealth     MetricQueryKey = "monitoring_backend_health"
	MetricProcessCapacityCurrent      MetricQueryKey = "process_capacity_current"
	MetricProcessCapacityLimit        MetricQueryKey = "process_capacity_limit"
	MetricProcessCapacityHeadroom     MetricQueryKey = "process_capacity_headroom"
	MetricProcessCapacityUtilization  MetricQueryKey = "process_capacity_utilization"
	MetricDatabasePoolCurrent         MetricQueryKey = "database_pool_current"
	MetricDatabasePoolLimit           MetricQueryKey = "database_pool_limit"
	MetricDatabasePoolHeadroom        MetricQueryKey = "database_pool_headroom"
	MetricDatabasePoolUtilization     MetricQueryKey = "database_pool_utilization"
	MetricOwnerCapacityAvailability   MetricQueryKey = "owner_capacity_availability"
	MetricOwnerCapacityCurrent        MetricQueryKey = "owner_capacity_current"
	MetricOwnerCapacityLimit          MetricQueryKey = "owner_capacity_limit"
	MetricOwnerCapacityEffectiveLimit MetricQueryKey = "owner_capacity_effective_limit"
	MetricOwnerCapacityHeadroom       MetricQueryKey = "owner_capacity_headroom"
	MetricOwnerCapacityUtilization    MetricQueryKey = "owner_capacity_utilization"
	MetricOwnerCapacityArrivalRate    MetricQueryKey = "owner_capacity_arrival_rate"
	MetricOwnerCapacityCompletionRate MetricQueryKey = "owner_capacity_completion_rate"
	MetricOwnerCapacityBacklog        MetricQueryKey = "owner_capacity_backlog"
	MetricOwnerCapacityOldestAge      MetricQueryKey = "owner_capacity_oldest_age"
	MetricOwnerCapacityWaitRate       MetricQueryKey = "owner_capacity_wait_rate"
	MetricOwnerCapacityWaitTimeRate   MetricQueryKey = "owner_capacity_wait_time_rate"
	MetricOwnerCapacityGrowthRate     MetricQueryKey = "owner_capacity_growth_rate"
	MetricOwnerCapacityDrainETA       MetricQueryKey = "owner_capacity_drain_eta"
	MetricOwnerCapacityExhaustionETA  MetricQueryKey = "owner_capacity_exhaustion_eta"
	MetricOwnerControlInfo            MetricQueryKey = "owner_control_info"
	MetricRequestErrorRatio           MetricQueryKey = "request_error_ratio"
	MetricRequestLatencyP95           MetricQueryKey = "request_latency_p95"
	MetricQueueAvailability           MetricQueryKey = "queue_availability"
	MetricQueueState                  MetricQueryKey = "queue_state"
	MetricQueueDepth                  MetricQueryKey = "queue_depth"
	MetricQueueOldestAge              MetricQueryKey = "queue_oldest_age"
	MetricQueueArrivalRate            MetricQueryKey = "queue_arrival_rate"
	MetricQueueCompletionRate         MetricQueryKey = "queue_completion_rate"
	MetricQueueDrainETA               MetricQueryKey = "queue_drain_eta"
)

type MetricSample struct {
	Labels     map[string]string `json:"labels"`
	ObservedAt time.Time         `json:"observed_at"`
	Value      float64           `json:"value"`
}

type MetricSeries struct {
	Labels  map[string]string `json:"labels"`
	Samples []MetricPoint     `json:"samples"`
}

type MetricPoint struct {
	ObservedAt time.Time `json:"observed_at"`
	Value      float64   `json:"value"`
}

type InstantMetricResult struct {
	QueryKey     MetricQueryKey     `json:"query_key"`
	Availability SignalAvailability `json:"availability"`
	Samples      []MetricSample     `json:"samples"`
}

type RangeMetricResult struct {
	QueryKey     MetricQueryKey     `json:"query_key"`
	Availability SignalAvailability `json:"availability"`
	Series       []MetricSeries     `json:"series"`
}
