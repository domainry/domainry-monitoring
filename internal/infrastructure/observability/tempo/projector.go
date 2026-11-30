package tempo

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

var safeSpanAttributes = map[string]struct{}{
	"domainry.owner": {}, "domainry.module": {}, "domainry.operation.key": {}, "domainry.operation.kind": {}, "domainry.span.kind": {}, "domainry.outcome": {}, "domainry.execution_id": {}, "domainry.content.reference": {}, "domainry.step": {},
	"domainry.error.code": {}, "domainry.error.kind": {}, "domainry.attempt": {}, "domainry.queue.wait_ms": {}, "domainry.job.operation": {}, "domainry.checkpoint": {}, "domainry.total": {}, "domainry.tool.name": {}, "domainry.finish_reason": {}, "domainry.evaluation.summary": {}, "domainry.thread_id": {},
	"domainry.dependency.kind": {}, "domainry.db.role": {}, "domainry.library": {},
	"domainry.gen_ai.first_token_ms": {}, "domainry.gen_ai.cost": {}, "gen_ai.system": {}, "gen_ai.operation.name": {}, "gen_ai.request.model": {}, "gen_ai.response.model": {}, "gen_ai.usage.input_tokens": {}, "gen_ai.usage.output_tokens": {}, "gen_ai.usage.total_tokens": {}, "gen_ai.usage.cost_usd": {},
	"http.request.method": {}, "http.route": {}, "http.response.status_code": {}, "server.address": {}, "server.port": {},
	"db.system.name": {}, "messaging.system": {}, "messaging.operation.type": {}, "dependency.name": {}, "dependency.operation": {}, "error.type": {},
}

func projectTrace(traceID string, response traceResponse) (monitoring.ExecutionTrace, error) {
	batches := response.Batches
	if len(batches) == 0 {
		batches = response.ResourceSpans
	}
	spans := make([]monitoring.ExecutionSpan, 0)
	links := make([]monitoring.ExecutionLink, 0)
	startNano, endNano := int64(0), int64(0)
	for _, batch := range batches {
		resource := values(batch.Resource.Attributes)
		service := boundedText(stringValue(resource["service.name"]), 128)
		if service == "" {
			service = "unknown"
		}
		for _, scope := range batch.ScopeSpans {
			for _, raw := range scope.Spans {
				rawTraceID := normalizedOTLPID(raw.TraceID, 16)
				rawSpanID := normalizedOTLPID(raw.SpanID, 8)
				if rawTraceID != traceID || rawSpanID == "" {
					continue
				}
				started, ended := parseInt64(raw.StartTimeUnixNano), parseInt64(raw.EndTimeUnixNano)
				if started <= 0 || ended < started {
					continue
				}
				attributes := allowedAttributes(raw.Attributes)
				span := monitoring.ExecutionSpan{
					SpanID: rawSpanID, ParentSpanID: normalizedOTLPID(raw.ParentSpanID, 8), Service: service,
					Owner: stringValue(attributes["domainry.owner"]), Module: stringValue(attributes["domainry.module"]),
					Name: boundedText(raw.Name, 256), Kind: normalizedKind(raw.Kind), Status: wireStatus(raw.Status.Code),
					StartedAt: time.Unix(0, started).UTC(), DurationMillis: float64(ended-started) / float64(time.Millisecond), Attributes: attributes,
					DetailSelector: traceDetailSelector(attributes),
				}
				spans = append(spans, span)
				if startNano == 0 || started < startNano {
					startNano = started
				}
				if ended > endNano {
					endNano = ended
				}
				for _, rawLink := range raw.Links {
					linkedTrace := normalizedOTLPID(rawLink.TraceID, 16)
					if linkedTrace == "" {
						continue
					}
					linkAttributes := allowedAttributes(rawLink.Attributes)
					link := monitoring.ExecutionLink{SourceSpanID: span.SpanID, TraceID: linkedTrace, ExecutionID: stringValue(linkAttributes["domainry.execution_id"])}
					if linkedSpan := normalizedOTLPID(rawLink.SpanID, 8); linkedSpan != "" {
						link.SpanID = linkedSpan
					}
					links = append(links, link)
				}
			}
		}
	}
	if len(spans) == 0 {
		return monitoring.ExecutionTrace{}, errors.New("Tempo trace contains no valid spans")
	}
	for index := range spans {
		spans[index].StartOffsetMillis = float64(spans[index].StartedAt.UnixNano()-startNano) / float64(time.Millisecond)
	}
	sort.Slice(spans, func(left, right int) bool {
		if spans[left].StartedAt.Equal(spans[right].StartedAt) {
			return spans[left].SpanID < spans[right].SpanID
		}
		return spans[left].StartedAt.Before(spans[right].StartedAt)
	})
	spanByID := make(map[string]monitoring.ExecutionSpan, len(spans))
	for _, span := range spans {
		spanByID[span.SpanID] = span
	}
	roots := make([]monitoring.ExecutionSpan, 0, 1)
	status := monitoring.TraceStatusOK
	for _, span := range spans {
		if span.Status == monitoring.TraceStatusError {
			status = monitoring.TraceStatusError
		}
		if _, parentExists := spanByID[span.ParentSpanID]; span.ParentSpanID == "" || !parentExists {
			roots = append(roots, span)
		}
	}
	if status == monitoring.TraceStatusOK {
		allUnknown := true
		for _, span := range spans {
			allUnknown = allUnknown && span.Status == monitoring.TraceStatusUnknown
		}
		if allUnknown {
			status = monitoring.TraceStatusUnknown
		}
	}
	if len(roots) == 0 {
		roots = append(roots, spans[0])
	}
	root := roots[0]
	for _, candidate := range roots[1:] {
		candidateEnd := candidate.StartedAt.Add(time.Duration(candidate.DurationMillis * float64(time.Millisecond)))
		rootEnd := root.StartedAt.Add(time.Duration(root.DurationMillis * float64(time.Millisecond)))
		if candidateEnd.After(rootEnd) {
			root = candidate
		}
	}
	return monitoring.ExecutionTrace{
		TraceID: traceID, RootSpanID: root.SpanID, RootService: root.Service, RootName: root.Name,
		StartedAt: time.Unix(0, startNano).UTC(), EndedAt: time.Unix(0, endNano).UTC(), DurationMillis: float64(endNano-startNano) / float64(time.Millisecond),
		Status: status, Spans: spans, CriticalPathSpanIDs: criticalPath(root.SpanID, spans), LinkedExecutions: uniqueLinks(links),
	}, nil
}

func traceDetailSelector(attributes map[string]any) *monitoringcontract.TraceDetailRequest {
	request := monitoringcontract.TraceDetailRequest{
		ContractVersion: monitoringcontract.TraceDetailContractVersion,
		Owner:           stringValue(attributes["domainry.owner"]), OwnerExecutionID: stringValue(attributes["domainry.execution_id"]),
		ContentReference: stringValue(attributes["domainry.content.reference"]), SpanKind: stringValue(attributes["domainry.span.kind"]),
		OperationKey: stringValue(attributes["domainry.operation.key"]),
	}
	if attempt, ok := attributes["domainry.attempt"].(int64); ok {
		value := int(attempt)
		request.Attempt = &value
	}
	if step, ok := attributes["domainry.step"].(int64); ok {
		value := int(step)
		request.Step = &value
	}
	if request.Validate() != nil {
		return nil
	}
	return &request
}

func criticalPath(rootID string, spans []monitoring.ExecutionSpan) []string {
	children := map[string][]monitoring.ExecutionSpan{}
	for _, span := range spans {
		children[span.ParentSpanID] = append(children[span.ParentSpanID], span)
	}
	path := []string{}
	current := rootID
	for current != "" {
		path = append(path, current)
		candidates := children[current]
		if len(candidates) == 0 {
			break
		}
		sort.Slice(candidates, func(left, right int) bool {
			leftEnd := candidates[left].StartedAt.Add(time.Duration(candidates[left].DurationMillis * float64(time.Millisecond)))
			rightEnd := candidates[right].StartedAt.Add(time.Duration(candidates[right].DurationMillis * float64(time.Millisecond)))
			if leftEnd.Equal(rightEnd) {
				return candidates[left].SpanID < candidates[right].SpanID
			}
			return leftEnd.After(rightEnd)
		})
		current = candidates[0].SpanID
	}
	return path
}

func uniqueLinks(links []monitoring.ExecutionLink) []monitoring.ExecutionLink {
	seen := map[string]struct{}{}
	result := make([]monitoring.ExecutionLink, 0, len(links))
	for _, link := range links {
		key := link.SourceSpanID + "\x00" + link.TraceID + "\x00" + link.SpanID + "\x00" + link.ExecutionID
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, link)
	}
	sort.Slice(result, func(left, right int) bool {
		if result[left].TraceID == result[right].TraceID {
			return result[left].SourceSpanID < result[right].SourceSpanID
		}
		return result[left].TraceID < result[right].TraceID
	})
	return result
}

func allowedAttributes(attributes []keyValue) map[string]any {
	result := map[string]any{}
	for _, attribute := range attributes {
		if _, allowed := safeSpanAttributes[attribute.Key]; !allowed {
			continue
		}
		if value, ok := primitive(attribute.Value); ok {
			result[attribute.Key] = value
		}
	}
	return result
}

func values(attributes []keyValue) map[string]any {
	result := make(map[string]any, len(attributes))
	for _, attribute := range attributes {
		if value, ok := primitive(attribute.Value); ok {
			result[attribute.Key] = value
		}
	}
	return result
}

func primitive(value anyValue) (any, bool) {
	if value.StringValue != "" {
		return boundedText(value.StringValue, 512), true
	}
	if len(value.IntValue) > 0 {
		var number json.Number
		decoder := json.NewDecoder(bytes.NewReader(value.IntValue))
		decoder.UseNumber()
		if err := decoder.Decode(&number); err == nil {
			if parsed, err := strconv.ParseInt(number.String(), 10, 64); err == nil {
				return parsed, true
			}
		}
		var text string
		if json.Unmarshal(value.IntValue, &text) == nil {
			if parsed, err := strconv.ParseInt(text, 10, 64); err == nil {
				return parsed, true
			}
		}
	}
	if value.DoubleValue != nil {
		return *value.DoubleValue, true
	}
	if value.BoolValue != nil {
		return *value.BoolValue, true
	}
	return nil, false
}

func wireStatus(raw json.RawMessage) monitoring.TraceStatus {
	value := strings.ToUpper(strings.Trim(string(raw), `"`))
	switch value {
	case "2", "STATUS_CODE_ERROR", "ERROR":
		return monitoring.TraceStatusError
	case "1", "STATUS_CODE_OK", "OK":
		return monitoring.TraceStatusOK
	default:
		return monitoring.TraceStatusUnknown
	}
}

func searchStatus(trace searchTrace) monitoring.TraceStatus {
	for _, set := range trace.SpanSets {
		for _, span := range set.Spans {
			if strings.Contains(strings.ToUpper(span.Status), "ERROR") {
				return monitoring.TraceStatusError
			}
		}
	}
	return monitoring.TraceStatusUnknown
}

func normalizedKind(value string) string {
	value = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(value, "SPAN_KIND_")))
	if value == "" {
		return "unspecified"
	}
	return value
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func boundedText(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) > limit {
		value = value[:limit]
	}
	return value
}

func parseInt64(value string) int64 {
	parsed, _ := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	return parsed
}

func normalizedOTLPID(value string, byteLength int) string {
	value = strings.TrimSpace(value)
	hexLength := byteLength * 2
	if len(value) == hexLength {
		normalized := strings.ToLower(value)
		if traceIDPattern.MatchString(normalized) {
			return normalized
		}
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(decoded) != byteLength {
		return ""
	}
	return hex.EncodeToString(decoded)
}
