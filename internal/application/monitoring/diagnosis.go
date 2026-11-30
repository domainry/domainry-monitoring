package monitoring

import (
	"fmt"
	"math"
	"strings"
	"time"
)

type SignalAvailability string

const (
	SignalAvailable     SignalAvailability = "available"
	SignalUnknown       SignalAvailability = "unknown"
	SignalStale         SignalAvailability = "stale"
	SignalNotConfigured SignalAvailability = "not_configured"
)

type Severity string

const (
	SeverityNormal   Severity = "normal"
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
	SeverityUnknown  Severity = "unknown"
)

type CapacityEvidence struct {
	Key                  string             `json:"key"`
	Owner                string             `json:"owner"`
	Service              string             `json:"service,omitempty"`
	Module               string             `json:"module,omitempty"`
	ResourceKind         string             `json:"resource_kind"`
	Availability         SignalAvailability `json:"availability"`
	ObservedAt           time.Time          `json:"observed_at,omitempty,omitzero"`
	Freshness            time.Duration      `json:"-"`
	Current              *float64           `json:"current,omitempty"`
	Limit                *float64           `json:"limit,omitempty"`
	Headroom             *float64           `json:"headroom,omitempty"`
	UtilizationRatio     *float64           `json:"utilization_ratio,omitempty"`
	ArrivalRate          *float64           `json:"arrival_rate,omitempty"`
	CompletionRate       *float64           `json:"completion_rate,omitempty"`
	Backlog              *float64           `json:"backlog,omitempty"`
	OldestAgeSeconds     *float64           `json:"oldest_age_seconds,omitempty"`
	WaitRate             *float64           `json:"wait_rate,omitempty"`
	WaitTimeRateSeconds  *float64           `json:"wait_time_rate_seconds,omitempty"`
	GrowthRate           *float64           `json:"growth_rate,omitempty"`
	DrainETASeconds      *float64           `json:"drain_eta_seconds,omitempty"`
	ExhaustionETASeconds *float64           `json:"exhaustion_eta_seconds,omitempty"`
}

type Diagnosis struct {
	Code       string           `json:"code"`
	Severity   Severity         `json:"severity"`
	Conclusion string           `json:"conclusion"`
	RootCause  string           `json:"root_cause"`
	Impact     string           `json:"impact"`
	Evidence   CapacityEvidence `json:"evidence"`
	Runbook    string           `json:"runbook"`
}

func DiagnoseCapacity(now time.Time, evidence CapacityEvidence) Diagnosis {
	result := Diagnosis{Code: "capacity.unknown", Severity: SeverityUnknown, Evidence: evidence, Runbook: "docs/runbooks/runtime-capacity.md"}
	if evidence.Availability == SignalAvailable && evidence.Freshness > 0 && (evidence.ObservedAt.IsZero() || now.Sub(evidence.ObservedAt) > evidence.Freshness) {
		evidence.Availability = SignalStale
		result.Evidence = evidence
	}
	switch evidence.Availability {
	case SignalUnknown:
		result.Conclusion = "容量数据采集失败，当前状态未知"
		result.RootCause = "Owner 没有返回可用的最新容量观测"
		result.Impact = "不能据此判断系统是否仍有余量，禁止把缺测值当作 0 或健康"
		return result
	case SignalStale:
		result.Code = "capacity.stale"
		result.Conclusion = "容量数据已过期，当前状态未知"
		result.RootCause = "最近一次 Owner 观测超过 freshness 窗口"
		result.Impact = "页面只能展示最后观测时间，不能继续显示绿色状态"
		return result
	case SignalNotConfigured:
		result.Code = "capacity.not_configured"
		result.Conclusion = "容量监控未配置"
		result.RootCause = "Owner 明确声明该资源没有可用容量来源"
		result.Impact = "无法计算余量、利用率和耗尽时间"
		return result
	case SignalAvailable:
	default:
		result.Conclusion = "容量可用性状态无效"
		result.RootCause = "Owner 返回了不受支持的 availability"
		result.Impact = "该观测被拒绝参与健康判断"
		return result
	}
	if !validNumber(evidence.Current) {
		result.Conclusion = "当前容量值缺失"
		result.RootCause = "已标记 available 的观测没有合法 current"
		result.Impact = "无法判断资源负载"
		return result
	}
	if !validPositive(evidence.Limit) {
		result.Code = "capacity.limit_unknown"
		result.Conclusion = fmt.Sprintf("当前值为 %.2f，但容量上限未知", *evidence.Current)
		result.RootCause = "Owner 没有提供正数形式的有效上限"
		result.Impact = "无法计算余量、利用率或耗尽时间"
		return result
	}
	current, limit := *evidence.Current, *evidence.Limit
	ratio := current / limit
	headroom := math.Max(limit-current, 0)
	result.Evidence.Headroom = number(headroom)
	result.Evidence.UtilizationRatio = number(ratio)
	result.Severity, result.Code = SeverityNormal, "capacity.normal"
	result.Conclusion = fmt.Sprintf("容量正常：当前 %.2f / 上限 %.2f，余量 %.2f", current, limit, headroom)
	result.RootCause = "当前利用率低于预警阈值"
	result.Impact = "暂未发现容量导致的业务影响"
	if ratio >= 1 {
		result.Severity, result.Code = SeverityCritical, "capacity.exhausted"
		result.Conclusion = fmt.Sprintf("容量已耗尽：当前 %.2f / 上限 %.2f", current, limit)
		result.RootCause = "当前使用量已达到或超过有效上限"
		result.Impact = "新请求、任务或连接可能被拒绝或持续积压"
	} else if ratio >= 0.95 {
		result.Severity, result.Code = SeverityCritical, "capacity.critical"
		result.Conclusion = fmt.Sprintf("容量接近耗尽：当前 %.2f / 上限 %.2f，仅余 %.2f", current, limit, headroom)
		result.RootCause = "容量利用率已达到 95%"
		result.Impact = "短时波动即可触发拒绝或排队"
	} else if ratio >= 0.80 {
		result.Severity, result.Code = SeverityWarning, "capacity.warning"
		result.Conclusion = fmt.Sprintf("容量余量偏低：当前 %.2f / 上限 %.2f，余量 %.2f", current, limit, headroom)
		result.RootCause = "容量利用率已达到 80%"
		result.Impact = "需要确认增长速度和下游余量"
	}
	if databasePoolCapacity(evidence.ResourceKind) && validNumber(evidence.WaitTimeRateSeconds) && *evidence.WaitTimeRateSeconds > .25 && result.Severity == SeverityNormal {
		result.Severity, result.Code = SeverityWarning, "capacity.database_wait_rising"
		result.Conclusion = fmt.Sprintf("数据库连接等待正在上升：每秒累计等待 %.3f 秒", *evidence.WaitTimeRateSeconds)
		result.RootCause = "连接池虽未达到利用率阈值，但请求正在等待可用连接"
		result.Impact = "数据库请求延迟会先于连接池完全耗尽而上升"
	}
	if storageCapacity(evidence.ResourceKind) && validPositive(evidence.GrowthRate) && validNumber(result.Evidence.Headroom) {
		eta := *result.Evidence.Headroom / *evidence.GrowthRate
		result.Evidence.ExhaustionETASeconds = number(eta)
		result.Conclusion += fmt.Sprintf("；按 6 小时增长趋势约 %.0f 秒后耗尽", eta)
	}
	if validNumber(evidence.ArrivalRate) && validNumber(evidence.CompletionRate) && validNumber(evidence.Backlog) && *evidence.Backlog > 0 {
		netGrowth := *evidence.ArrivalRate - *evidence.CompletionRate
		if netGrowth >= 0 {
			if result.Severity == SeverityNormal {
				result.Severity = SeverityWarning
			}
			result.Code = "capacity.queue_not_converging"
			result.RootCause = fmt.Sprintf("到达速率 %.2f 不低于完成速率 %.2f，积压 %.2f 无法收敛", *evidence.ArrivalRate, *evidence.CompletionRate, *evidence.Backlog)
			result.Impact = "队列年龄和等待时间会继续增长"
			if netGrowth > 0 && headroom > 0 {
				eta := headroom / netGrowth
				result.Evidence.ExhaustionETASeconds = number(eta)
				result.Conclusion += fmt.Sprintf("，按当前净增长约 %.0f 秒后耗尽", eta)
			}
		} else {
			eta := *evidence.Backlog / -netGrowth
			result.Evidence.DrainETASeconds = number(eta)
			result.Conclusion += fmt.Sprintf("；按当前吞吐约 %.0f 秒排空积压", eta)
		}
	}
	return result
}

func databasePoolCapacity(kind string) bool {
	return kind == "db_pool" || kind == "database_pool"
}

func storageCapacity(kind string) bool {
	return strings.Contains(kind, "storage") || strings.Contains(kind, "disk") || strings.Contains(kind, "artifact")
}

func validNumber(value *float64) bool {
	return value != nil && !math.IsNaN(*value) && !math.IsInf(*value, 0) && *value >= 0
}

func validPositive(value *float64) bool { return validNumber(value) && *value > 0 }

func number(value float64) *float64 { return &value }
