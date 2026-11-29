package monitoring

import "time"

type MetricQueryKey string

const (
	MetricTargetHealth               MetricQueryKey = "target_health"
	MetricMonitoringBackendHealth    MetricQueryKey = "monitoring_backend_health"
	MetricProcessCapacityCurrent     MetricQueryKey = "process_capacity_current"
	MetricProcessCapacityLimit       MetricQueryKey = "process_capacity_limit"
	MetricProcessCapacityHeadroom    MetricQueryKey = "process_capacity_headroom"
	MetricProcessCapacityUtilization MetricQueryKey = "process_capacity_utilization"
	MetricDatabasePoolCurrent        MetricQueryKey = "database_pool_current"
	MetricDatabasePoolLimit          MetricQueryKey = "database_pool_limit"
	MetricDatabasePoolHeadroom       MetricQueryKey = "database_pool_headroom"
	MetricDatabasePoolUtilization    MetricQueryKey = "database_pool_utilization"
	MetricRequestErrorRatio          MetricQueryKey = "request_error_ratio"
	MetricRequestLatencyP95          MetricQueryKey = "request_latency_p95"
	MetricQueueDepth                 MetricQueryKey = "queue_depth"
	MetricQueueOldestAge             MetricQueryKey = "queue_oldest_age"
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
