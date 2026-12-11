package service

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// Gin context keys used by Ops error logger for capturing upstream error details.
// These keys are set by gateway services and consumed by handler/ops_error_logger.go.
const (
	OpsUpstreamStatusCodeKey   = "ops_upstream_status_code"
	OpsUpstreamErrorMessageKey = "ops_upstream_error_message"
	OpsUpstreamErrorDetailKey  = "ops_upstream_error_detail"
	OpsUpstreamErrorsKey       = "ops_upstream_errors"
	opsOpenAIProxySnapshotKey  = "ops_openai_proxy_snapshot"

	// OpsUpstreamEndpointKey 保存最近一次真实出站尝试的端点路径。由各实际
	// forwarder 在发送前写入；GetUpstreamEndpoint（handler）优先消费它，
	// 使失败日志报告真实上游路径而不是按 group/platform 推导的入站路径
	// （例如 composite 组 inbound=/v1/chat/completions 实际打到 /v1/messages）。
	OpsUpstreamEndpointKey = "ops_upstream_endpoint"

	// Optional stage latencies (milliseconds) for troubleshooting and alerting.
	OpsAuthLatencyMsKey      = "ops_auth_latency_ms"
	OpsRoutingLatencyMsKey   = "ops_routing_latency_ms"
	OpsUpstreamLatencyMsKey  = "ops_upstream_latency_ms"
	OpsResponseLatencyMsKey  = "ops_response_latency_ms"
	OpsTimeToFirstTokenMsKey = "ops_time_to_first_token_ms"
	OpsUpstreamModelKey      = "ops_upstream_model"
	// OpenAI WS 关键观测字段
	OpsOpenAIWSQueueWaitMsKey = "ops_openai_ws_queue_wait_ms"
	OpsOpenAIWSConnPickMsKey  = "ops_openai_ws_conn_pick_ms"
	OpsOpenAIWSConnReusedKey  = "ops_openai_ws_conn_reused"
	OpsOpenAIWSConnIDKey      = "ops_openai_ws_conn_id"

	// OpsSkipPassthroughKey 由 applyErrorPassthroughRule 在命中 skip_monitoring=true 的规则时设置。
	// ops_error_logger 中间件检查此 key，为 true 时跳过错误记录。
	OpsSkipPassthroughKey = "ops_skip_passthrough"

	// OpsStreamErrorKey 保存 handleStreamingAwareError 在「响应已固化为 HTTP 200 的 SSE 流」
	// 上就地(in-band)补发错误帧时记录的 OpsStreamError。因为 wire 状态码停留在 200，
	// ops_error_logger 的 status>=400 采集路径永远不会触发，这类流内失败
	//（例如等待并发槽位超时后回退的限流、Wait 后二次计费校验失败）本会在错误看板里隐形。
	OpsStreamErrorKey  = "ops_stream_error"
	OpsStreamErrorsKey = "ops_stream_errors"
	OpsStreamTurnKey   = "ops_stream_turn"

	// Client-side configuration denials should remain visible in ops_error_logs,
	// but should be excluded from SLA/error-rate calculations.
	// ResponseCommittedKey 由 handleErrorResponse 系列函数在写完 HTTP 错误响应后设置。
	// ensureForwardErrorResponse 检查此 key，为 true 时跳过兜底写入，避免在已完成的 JSON 后追加 SSE。
	ResponseCommittedKey = "response_committed"

	OpsClientBusinessLimitedKey                           = "ops_client_business_limited"
	OpsClientBusinessLimitedReasonKey                     = "ops_client_business_limited_reason"
	OpsClientBusinessLimitedReasonIPRestriction           = "api_key_ip_restriction"
	OpsClientBusinessLimitedReasonAPIKeyGroupUnavailable  = "api_key_group_unavailable"
	OpsClientBusinessLimitedReasonAPIKeyGroupUnassigned   = "api_key_group_unassigned"
	OpsClientBusinessLimitedReasonLocalFeatureGate        = "local_feature_gate"
	OpsClientBusinessLimitedReasonLocalPolicyDenied       = "local_policy_denied"
	OpsClientBusinessLimitedReasonLocalModelConfiguration = "local_model_configuration"
)

func MarkResponseCommitted(c *gin.Context) { c.Set(ResponseCommittedKey, true) }

func IsResponseCommitted(c *gin.Context) bool {
	v, ok := c.Get(ResponseCommittedKey)
	if !ok {
		return false
	}
	b, _ := v.(bool)
	return b
}

func SetOpsLatencyMs(c *gin.Context, key string, value int64) {
	if c == nil || strings.TrimSpace(key) == "" || value < 0 {
		return
	}
	c.Set(key, value)
}

func SetOpsUpstreamModel(c *gin.Context, model string) {
	if c == nil {
		return
	}
	if model = strings.TrimSpace(model); model != "" {
		c.Set(OpsUpstreamModelKey, model)
	}
}

// ClearOpsUpstreamModel invalidates attempt-scoped model attribution before a
// newly selected account starts credential resolution or upstream dispatch.
func ClearOpsUpstreamModel(c *gin.Context) {
	if c != nil {
		c.Set(OpsUpstreamModelKey, "")
	}
}

// SetOpsUpstreamEndpoint records the endpoint path of the current outbound
// attempt. Call it immediately before the request is dispatched so that error
// paths (404/500, transport failures) still report the real upstream target.
// Only the URL path is stored — never query strings, userinfo or credentials.
func SetOpsUpstreamEndpoint(c *gin.Context, endpoint string) {
	if c == nil {
		return
	}
	if endpoint = strings.TrimSpace(endpoint); endpoint != "" {
		c.Set(OpsUpstreamEndpointKey, endpoint)
	}
}

// GetOpsUpstreamEndpoint returns the endpoint recorded by the latest outbound
// attempt in this request, or "" when no attempt was recorded.
func GetOpsUpstreamEndpoint(c *gin.Context) string {
	if c == nil {
		return ""
	}
	value, exists := c.Get(OpsUpstreamEndpointKey)
	if !exists {
		return ""
	}
	endpoint, _ := value.(string)
	return strings.TrimSpace(endpoint)
}

// ClearOpsUpstreamEndpoint invalidates attempt-scoped endpoint attribution
// before a newly selected account starts its forward attempt.
func ClearOpsUpstreamEndpoint(c *gin.Context) {
	if c == nil {
		return
	}
	c.Set(OpsUpstreamEndpointKey, "")
}

// SetOpsUpstreamRequestTarget snapshots the actual outbound request target and
// the final mapped model immediately before dispatch. It is called by real
// forwarders once the http.Request is built; a request that later fails still
// keeps the metadata for ops error attribution.
func SetOpsUpstreamRequestTarget(c *gin.Context, req *http.Request, model string) {
	if c == nil || req == nil || req.URL == nil {
		return
	}
	SetOpsUpstreamEndpoint(c, req.URL.Path)
	SetOpsUpstreamModel(c, model)
}

func MarkOpsClientBusinessLimited(c *gin.Context, reason string) {
	if c == nil {
		return
	}
	c.Set(OpsClientBusinessLimitedKey, true)
	if reason = strings.TrimSpace(reason); reason != "" {
		c.Set(OpsClientBusinessLimitedReasonKey, reason)
	}
}

func HasOpsClientBusinessLimited(c *gin.Context) bool {
	if c == nil {
		return false
	}
	v, ok := c.Get(OpsClientBusinessLimitedKey)
	if !ok {
		return false
	}
	marked, _ := v.(bool)
	return marked
}

func OpsClientBusinessLimitedReason(c *gin.Context) string {
	if c == nil {
		return ""
	}
	v, ok := c.Get(OpsClientBusinessLimitedReasonKey)
	if !ok {
		return ""
	}
	reason, _ := v.(string)
	return strings.TrimSpace(reason)
}

// OpsStreamError 描述网关在「响应状态已固化为 200」之后（keepalive ping 或部分数据
// 已 flush）就地以 SSE error 帧形式返回的错误。由于 HTTP 状态码停留在 200，
// 而 ops_error_logger 以 status>=400 为采集触发条件，这类流内失败
// （并发限流回退、Wait 后二次计费校验失败、流开始后才无可用账号等）本会在错误看板里
// 完全隐形。handler.handleStreamingAwareError 负责标记，ops_error_logger 中间件在
// status<400 分支消费它并补记一条错误日志。
type OpsStreamError struct {
	// ErrType 是写入 SSE 帧的对客错误类型（如 rate_limit_error / upstream_error / api_error）。
	ErrType string
	// Code 是可选的稳定错误分类；用于既保留通用 OpenAI error.type，又向客户端和 Ops
	// 暴露可编程判断的细分类（如 upstream_http2_stream_error）。
	Code string
	// Message 是写入 SSE 帧的对客错误消息。
	Message string
	// IntendedStatus 是流若未固化本应返回的 HTTP 状态码（如并发限流的 429）。
	// 默认仅用于错误分级；CountTowardsSLA=true 时也作为 Ops 的逻辑状态码。
	IntendedStatus int
	// CountTowardsSLA 表示虽然 wire 状态已固化为 200，请求在应用语义上仍然失败，
	// Ops 应使用 IntendedStatus 计入错误率/SLA。
	CountTowardsSLA bool
	// Turn identifies a WebSocket turn. HTTP/SSE requests leave it at zero.
	Turn            int
	SkipMonitoring  bool
	AccountID       int64
	UpstreamModel   string
	UpstreamStatus  int
	UpstreamMessage string
	UpstreamDetail  string
	UpstreamErrors  []*OpsUpstreamErrorEvent
	RequestScoped   bool
	NonStream       bool
}

const maxOpsStreamErrorsPerRequest = 64

// BeginOpsStreamTurn resets attempt-local Ops state for a new WebSocket turn.
func BeginOpsStreamTurn(c *gin.Context, turn int) {
	if c == nil || turn <= 0 {
		return
	}
	c.Set(OpsStreamTurnKey, turn)
	c.Set(OpsSkipPassthroughKey, false)
	c.Set(OpsUpstreamErrorsKey, []*OpsUpstreamErrorEvent{})
	c.Set(OpsUpstreamStatusCodeKey, 0)
	c.Set(OpsUpstreamErrorMessageKey, "")
	c.Set(OpsUpstreamErrorDetailKey, "")
}

// MarkOpsStreamError 记录一次就地 SSE 错误，供 ops 日志采集。
// 采用「首个标记生效」策略：同一请求若先后补发多帧（如上游透传错误后又追加通用兜底帧），
// 保留最先记录的根因错误，而不是被后续的 "Upstream request failed" 覆盖。
func MarkOpsStreamError(c *gin.Context, errType, message string, intendedStatus int) {
	markOpsStreamError(c, OpsStreamError{
		ErrType:        errType,
		Message:        message,
		IntendedStatus: intendedStatus,
	})
}

// MarkOpsStreamFailure records an in-band stream error that represents a failed
// request and therefore must count towards Ops error rate/SLA despite HTTP 200
// already being committed on the wire.
func MarkOpsStreamFailure(c *gin.Context, errType, code, message string, intendedStatus int) {
	markOpsStreamError(c, OpsStreamError{
		ErrType:         errType,
		Code:            code,
		Message:         message,
		IntendedStatus:  intendedStatus,
		CountTowardsSLA: true,
	})
}

func MarkOpsStreamErrorValue(c *gin.Context, streamErr OpsStreamError) {
	markOpsStreamError(c, streamErr)
}

func markOpsStreamError(c *gin.Context, streamErr OpsStreamError) {
	if c == nil {
		return
	}
	streamErr.ErrType = strings.TrimSpace(streamErr.ErrType)
	streamErr.Code = strings.TrimSpace(streamErr.Code)
	streamErr.Message = strings.TrimSpace(streamErr.Message)
	if !streamErr.RequestScoped {
		streamErr.SkipMonitoring = currentOpsFailureSkipMonitoring(c)
	}
	snapshotOpsStreamErrorContext(c, &streamErr)
	if GetOpenAIClientTransport(c) == OpenAIClientTransportWS {
		if value, ok := c.Get(OpsStreamTurnKey); ok {
			streamErr.Turn, _ = value.(int)
		}
		var errorsForRequest []OpsStreamError
		if value, ok := c.Get(OpsStreamErrorsKey); ok {
			errorsForRequest, _ = value.([]OpsStreamError)
		}
		if len(errorsForRequest) > 0 && errorsForRequest[len(errorsForRequest)-1].Turn == streamErr.Turn {
			return
		}
		errorsForRequest = append(errorsForRequest, streamErr)
		if len(errorsForRequest) > maxOpsStreamErrorsPerRequest {
			errorsForRequest = append([]OpsStreamError(nil), errorsForRequest[len(errorsForRequest)-maxOpsStreamErrorsPerRequest:]...)
		}
		c.Set(OpsStreamErrorsKey, errorsForRequest)
		c.Set(OpsStreamErrorKey, streamErr)
		return
	}
	if _, exists := c.Get(OpsStreamErrorKey); exists {
		return
	}
	c.Set(OpsStreamErrorKey, streamErr)
}

func snapshotOpsStreamErrorContext(c *gin.Context, streamErr *OpsStreamError) {
	if c == nil || streamErr == nil {
		return
	}
	if c.Request != nil {
		if accountID, ok := c.Request.Context().Value(ctxkey.AccountID).(int64); ok && accountID > 0 {
			streamErr.AccountID = accountID
		}
	}
	if value, ok := c.Get(OpsUpstreamModelKey); ok {
		streamErr.UpstreamModel, _ = value.(string)
		streamErr.UpstreamModel = strings.TrimSpace(streamErr.UpstreamModel)
	}
	if streamErr.RequestScoped {
		return
	}
	if value, ok := c.Get(OpsUpstreamStatusCodeKey); ok {
		switch status := value.(type) {
		case int:
			streamErr.UpstreamStatus = status
		case int64:
			streamErr.UpstreamStatus = int(status)
		}
	}
	if value, ok := c.Get(OpsUpstreamErrorMessageKey); ok {
		streamErr.UpstreamMessage, _ = value.(string)
		streamErr.UpstreamMessage = strings.TrimSpace(streamErr.UpstreamMessage)
	}
	if value, ok := c.Get(OpsUpstreamErrorDetailKey); ok {
		streamErr.UpstreamDetail, _ = value.(string)
		streamErr.UpstreamDetail = strings.TrimSpace(streamErr.UpstreamDetail)
	}
	if value, ok := c.Get(OpsUpstreamErrorsKey); ok {
		if events, ok := value.([]*OpsUpstreamErrorEvent); ok {
			streamErr.UpstreamErrors = make([]*OpsUpstreamErrorEvent, 0, len(events))
			for _, event := range events {
				if event == nil {
					streamErr.UpstreamErrors = append(streamErr.UpstreamErrors, nil)
					continue
				}
				copyOfEvent := *event
				streamErr.UpstreamErrors = append(streamErr.UpstreamErrors, &copyOfEvent)
			}
		}
	}
}

func currentOpsFailureSkipMonitoring(c *gin.Context) bool {
	if c == nil {
		return false
	}
	if value, ok := c.Get(OpsSkipPassthroughKey); ok {
		if skip, _ := value.(bool); skip {
			return true
		}
	}
	if value, ok := c.Get(OpsUpstreamErrorsKey); ok {
		if events, ok := value.([]*OpsUpstreamErrorEvent); ok {
			for i := len(events) - 1; i >= 0; i-- {
				if events[i] != nil {
					return events[i].SkipMonitoring
				}
			}
		}
	}
	return false
}

// GetOpsStreamError 返回本请求记录的就地 SSE 错误（若有）。
func GetOpsStreamError(c *gin.Context) (OpsStreamError, bool) {
	if c == nil {
		return OpsStreamError{}, false
	}
	v, ok := c.Get(OpsStreamErrorKey)
	if !ok {
		return OpsStreamError{}, false
	}
	se, ok := v.(OpsStreamError)
	return se, ok
}

func GetOpsStreamErrors(c *gin.Context) []OpsStreamError {
	if c == nil {
		return nil
	}
	if value, ok := c.Get(OpsStreamErrorsKey); ok {
		if errorsForRequest, ok := value.([]OpsStreamError); ok && len(errorsForRequest) > 0 {
			return append([]OpsStreamError(nil), errorsForRequest...)
		}
	}
	if streamErr, ok := GetOpsStreamError(c); ok {
		return []OpsStreamError{streamErr}
	}
	return nil
}

// SetOpsUpstreamError is the exported wrapper for setOpsUpstreamError, used by
// handler-layer code (e.g. failover-exhausted paths) that needs to record the
// original upstream status code before mapping it to a client-facing code.
func SetOpsUpstreamError(c *gin.Context, upstreamStatusCode int, upstreamMessage, upstreamDetail string) {
	setOpsUpstreamError(c, upstreamStatusCode, upstreamMessage, upstreamDetail)
}

func setOpsUpstreamError(c *gin.Context, upstreamStatusCode int, upstreamMessage, upstreamDetail string) {
	if c == nil {
		return
	}
	if upstreamStatusCode > 0 {
		c.Set(OpsUpstreamStatusCodeKey, upstreamStatusCode)
	}
	if msg := strings.TrimSpace(upstreamMessage); msg != "" {
		c.Set(OpsUpstreamErrorMessageKey, msg)
	}
	if detail := strings.TrimSpace(upstreamDetail); detail != "" {
		c.Set(OpsUpstreamErrorDetailKey, detail)
	}
}

// OpsUpstreamErrorEvent describes one upstream error attempt during a single gateway request.
// It is stored in ops_error_logs.upstream_errors as a JSON array.
type OpsUpstreamErrorEvent struct {
	AtUnixMs int64 `json:"at_unix_ms,omitempty"`

	// Passthrough 表示本次请求是否命中“原样透传（仅替换认证）”分支。
	// 该字段用于排障与灰度评估；存入 JSON，不涉及 DB schema 变更。
	Passthrough bool `json:"passthrough,omitempty"`

	// Context
	Platform    string `json:"platform,omitempty"`
	AccountID   int64  `json:"account_id,omitempty"`
	AccountName string `json:"account_name,omitempty"`

	// Proxy attribution is an immutable, credential-free snapshot of the route
	// used by this attempt. ProxyID is null for direct and unknown routes;
	// ProxyName distinguishes direct/no_proxy from unknown. Never add proxy
	// URLs, hosts, IPs, usernames, passwords, or full proxy configuration here.
	ProxyID   *int64 `json:"proxy_id"`
	ProxyName string `json:"proxy_name"`

	// DroppedEarlierAttempts is set on the oldest retained event when queue
	// bounds force earlier attempts of this request to be discarded.
	DroppedEarlierAttempts int `json:"dropped_earlier_attempts,omitempty"`

	// Outcome
	UpstreamStatusCode int    `json:"upstream_status_code,omitempty"`
	UpstreamRequestID  string `json:"upstream_request_id,omitempty"`

	// UpstreamURL is the actual upstream URL that was called (host + path, query/fragment stripped).
	// Helps debug 404/routing errors by showing which endpoint was targeted.
	UpstreamURL string `json:"upstream_url,omitempty"`

	// Best-effort upstream response capture (sanitized+trimmed).
	UpstreamResponseBody string `json:"upstream_response_body,omitempty"`

	// Kind: http_error | request_error | retry_exhausted | failover
	Kind string `json:"kind,omitempty"`
	// Stage/Scope/Reason distinguish credential acquisition from inference
	// without overloading upstream_status_code with a synthetic HTTP status.
	Stage  string `json:"stage,omitempty"`
	Scope  string `json:"scope,omitempty"`
	Reason string `json:"reason,omitempty"`

	Message string `json:"message,omitempty"`
	Detail  string `json:"detail,omitempty"`

	// ReportedHeaders are the request headers this attempt sent upstream that
	// were produced by header-override variables ({{user_id}} etc.), keyed by
	// lowercase header name. Only variable-driven headers are captured: static
	// override values may hold relay secrets and must never be logged here.
	ReportedHeaders map[string]string `json:"reported_headers,omitempty"`

	// SkipMonitoring is request-local rule state. It is intentionally excluded
	// from persisted attempt JSON. Only the final client-visible failure may use
	// it to suppress an Ops error record; recovered attempts remain telemetry.
	SkipMonitoring bool `json:"-"`
}

type opsUpstreamProxyMode uint8

const (
	opsUpstreamProxyUnknown opsUpstreamProxyMode = iota
	opsUpstreamProxyDirect
	opsUpstreamProxyManaged

	opsProxyNameDirect  = "direct/no_proxy"
	opsProxyNameUnknown = "unknown"
	opsProxyNameUnnamed = "proxy"
)

var (
	opsProxyCredentialPattern = regexp.MustCompile(`(?i)(?:^|[\s,;])(?:user(?:name)?|pass(?:word)?|passwd|pwd|token|secret)(?:\s*[:=]\s*|\s+)\S`)
	opsProxyIPv4Pattern       = regexp.MustCompile(`(?:^|[^0-9])((?:[0-9]{1,3}\.){3}[0-9]{1,3})(?:$|[^0-9])`)
)

// opsUpstreamProxySnapshot contains only scalar attribution. It deliberately
// cannot retain the mutable Account/Proxy or any proxy connection material.
type opsUpstreamProxySnapshot struct {
	mode      opsUpstreamProxyMode
	proxyID   int64
	proxyName string
}

func newOpsUpstreamProxySnapshot(account *Account, proxyURL string, directWhenEmpty bool) opsUpstreamProxySnapshot {
	if strings.TrimSpace(proxyURL) == "" {
		if directWhenEmpty {
			return opsUpstreamProxySnapshot{mode: opsUpstreamProxyDirect, proxyName: opsProxyNameDirect}
		}
		return opsUpstreamProxySnapshot{mode: opsUpstreamProxyUnknown, proxyName: opsProxyNameUnknown}
	}
	if account == nil {
		return opsUpstreamProxySnapshot{mode: opsUpstreamProxyUnknown, proxyName: opsProxyNameUnknown}
	}
	proxy := account.requestProxy()
	if proxy == nil || proxy.ID <= 0 {
		return opsUpstreamProxySnapshot{mode: opsUpstreamProxyUnknown, proxyName: opsProxyNameUnknown}
	}
	name := sanitizeManagedOpsProxyName(proxy.Name)
	return opsUpstreamProxySnapshot{mode: opsUpstreamProxyManaged, proxyID: proxy.ID, proxyName: name}
}

// freezeOpenAIHTTPUpstreamProxy snapshots the exact route input immediately
// before an OpenAI HTTP attempt. An empty proxy URL is explicitly direct.
func freezeOpenAIHTTPUpstreamProxy(c *gin.Context, account *Account, proxyURL string) {
	freezeUsageEgress(c, account, proxyURL, true)
	if account == nil || !account.IsOpenAI() {
		setOpsUpstreamProxySnapshot(c, opsUpstreamProxySnapshot{mode: opsUpstreamProxyUnknown, proxyName: opsProxyNameUnknown})
		return
	}
	setOpsUpstreamProxySnapshot(c, newOpsUpstreamProxySnapshot(account, proxyURL, true))
}

// freezeOpenAIWSUpstreamProxy snapshots the exact route input immediately
// before an OpenAI WebSocket acquire/dial. Without a managed proxy the
// websocket default client may honor environment proxies, so attribution is
// unknown rather than direct.
func freezeOpenAIWSUpstreamProxy(c *gin.Context, account *Account, proxyURL string) {
	freezeUsageEgress(c, account, proxyURL, false)
	if account == nil || !account.IsOpenAI() {
		setOpsUpstreamProxySnapshot(c, opsUpstreamProxySnapshot{mode: opsUpstreamProxyUnknown, proxyName: opsProxyNameUnknown})
		return
	}
	setOpsUpstreamProxySnapshot(c, newOpsUpstreamProxySnapshot(account, proxyURL, false))
}

func setOpsUpstreamProxySnapshot(c *gin.Context, snapshot opsUpstreamProxySnapshot) {
	if c == nil {
		return
	}
	c.Set(opsOpenAIProxySnapshotKey, snapshot)
}

func currentOpsUpstreamProxySnapshot(c *gin.Context) opsUpstreamProxySnapshot {
	if c != nil {
		if value, ok := c.Get(opsOpenAIProxySnapshotKey); ok {
			if snapshot, ok := value.(opsUpstreamProxySnapshot); ok {
				return snapshot
			}
		}
	}
	return opsUpstreamProxySnapshot{mode: opsUpstreamProxyUnknown, proxyName: opsProxyNameUnknown}
}

// OpsUpstreamProxyAttribution returns the immutable proxy snapshot captured
// immediately before the current OpenAI upstream attempt. Successful access
// logs use this instead of reading the mutable Account after failover.
func OpsUpstreamProxyAttribution(c *gin.Context) (*int64, string, bool) {
	if c == nil {
		return nil, "", false
	}
	if _, exists := c.Get(opsOpenAIProxySnapshotKey); !exists {
		return nil, "", false
	}
	snapshot := currentOpsUpstreamProxySnapshot(c)
	switch snapshot.mode {
	case opsUpstreamProxyDirect:
		return nil, opsProxyNameDirect, true
	case opsUpstreamProxyManaged:
		if snapshot.proxyID <= 0 {
			return nil, opsProxyNameUnknown, true
		}
		proxyID := snapshot.proxyID
		return &proxyID, sanitizeManagedOpsProxyName(snapshot.proxyName), true
	default:
		return nil, opsProxyNameUnknown, true
	}
}

func applyOpsUpstreamProxySnapshot(ev *OpsUpstreamErrorEvent, snapshot opsUpstreamProxySnapshot) {
	if ev == nil {
		return
	}
	ev.ProxyID = nil
	switch snapshot.mode {
	case opsUpstreamProxyDirect:
		ev.ProxyName = opsProxyNameDirect
	case opsUpstreamProxyManaged:
		if snapshot.proxyID <= 0 {
			ev.ProxyName = opsProxyNameUnknown
			return
		}
		proxyID := snapshot.proxyID
		ev.ProxyID = &proxyID
		ev.ProxyName = sanitizeManagedOpsProxyName(snapshot.proxyName)
	default:
		ev.ProxyName = opsProxyNameUnknown
	}
}

// appendOpenAIOpsUpstreamError binds an OpenAI error to the immutable route
// snapshot frozen before that attempt was dispatched.
func appendOpenAIOpsUpstreamError(c *gin.Context, ev OpsUpstreamErrorEvent) {
	applyOpsUpstreamProxySnapshot(&ev, currentOpsUpstreamProxySnapshot(c))
	appendOpsUpstreamError(c, ev)
}

func opsUpstreamProxyAttribution(account *Account) (*int64, string) {
	if account == nil {
		return nil, opsProxyNameUnknown
	}
	proxy := account.requestProxy()
	if proxy == nil {
		return nil, opsProxyNameDirect
	}
	if proxy.ID <= 0 {
		return nil, opsProxyNameUnknown
	}
	proxyID := proxy.ID
	return &proxyID, sanitizeManagedOpsProxyName(proxy.Name)
}

func opsUpstreamProxyID(account *Account) *int64 {
	proxyID, _ := opsUpstreamProxyAttribution(account)
	return proxyID
}

func opsUpstreamProxyName(account *Account) string {
	_, name := opsUpstreamProxyAttribution(account)
	return name
}

func opsUpstreamWSProxyAttribution(account *Account) (*int64, string) {
	proxyID, name := opsUpstreamProxyAttribution(account)
	if proxyID == nil {
		return nil, opsProxyNameUnknown
	}
	return proxyID, name
}

func setUnknownOpsUpstreamProxy(ev *OpsUpstreamErrorEvent) {
	if ev == nil {
		return
	}
	ev.ProxyID = nil
	ev.ProxyName = opsProxyNameUnknown
}

func normalizeOpsUpstreamProxyAttribution(ev *OpsUpstreamErrorEvent) {
	if ev == nil {
		return
	}
	if ev.ProxyID != nil && *ev.ProxyID <= 0 {
		ev.ProxyID = nil
	}
	if ev.ProxyID != nil {
		ev.ProxyName = sanitizeManagedOpsProxyName(ev.ProxyName)
		return
	}
	if strings.TrimSpace(strings.ToValidUTF8(ev.ProxyName, "")) != opsProxyNameDirect {
		setUnknownOpsUpstreamProxy(ev)
		return
	}
	ev.ProxyName = opsProxyNameDirect
}

func sanitizeManagedOpsProxyName(raw string) string {
	name := sanitizeOpsProxyName(raw)
	if name == opsProxyNameDirect || name == opsProxyNameUnknown {
		return opsProxyNameUnnamed
	}
	return name
}

// sanitizeOpsProxyName keeps only an operator-friendly label. Any value that
// resembles a proxy locator or credential is intentionally reduced to a
// generic label; ProxyID remains the durable route attribution.
func sanitizeOpsProxyName(raw string) string {
	name := strings.TrimSpace(strings.ToValidUTF8(raw, ""))
	if name == "" {
		return opsProxyNameUnnamed
	}
	if strings.Contains(name, "://") || strings.ContainsAny(name, "@?#") ||
		opsProxyCredentialPattern.MatchString(name) || containsOpsProxyNetworkLocator(name) {
		return opsProxyNameUnnamed
	}
	return truncateString(name, 128)
}

func containsOpsProxyNetworkLocator(name string) bool {
	for _, match := range opsProxyIPv4Pattern.FindAllStringSubmatch(name, -1) {
		if len(match) > 1 && net.ParseIP(match[1]) != nil {
			return true
		}
	}
	for _, token := range strings.Fields(name) {
		token = strings.Trim(token, `"'(),;<>`)
		if token == "" {
			continue
		}
		if host, port, err := net.SplitHostPort(token); err == nil && strings.TrimSpace(host) != "" && port != "" {
			return true
		}
		if separator := strings.IndexAny(token, `/\\`); separator > 0 {
			locator := strings.Trim(token[:separator], "[]{}")
			if net.ParseIP(locator) != nil || looksLikeOpsProxyHostname(locator) {
				return true
			}
		}
		token = strings.Trim(token, "[]{}")
		if net.ParseIP(token) != nil || looksLikeOpsProxyHostname(token) {
			return true
		}
	}
	return false
}

func looksLikeOpsProxyHostname(value string) bool {
	value = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), ".")
	if value == "localhost" {
		return true
	}
	labels := strings.Split(value, ".")
	if len(labels) < 2 {
		return false
	}
	lastHasLetter := false
	for i, label := range labels {
		if label == "" || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
				return false
			}
			if i == len(labels)-1 && ch >= 'a' && ch <= 'z' {
				lastHasLetter = true
			}
		}
	}
	return lastHasLetter
}

func appendOpsUpstreamError(c *gin.Context, ev OpsUpstreamErrorEvent) {
	if c == nil {
		return
	}
	if ev.ReportedHeaders == nil && c.Request != nil {
		ev.ReportedHeaders = headerOverrideReportedHeaders(c.Request.Context(), ev.AccountID)
	}
	if ev.AtUnixMs <= 0 {
		ev.AtUnixMs = time.Now().UnixMilli()
	}
	ev.Platform = strings.TrimSpace(ev.Platform)
	normalizeOpsUpstreamProxyAttribution(&ev)
	ev.UpstreamRequestID = strings.TrimSpace(ev.UpstreamRequestID)
	ev.UpstreamResponseBody = strings.TrimSpace(ev.UpstreamResponseBody)
	ev.Kind = strings.TrimSpace(ev.Kind)
	ev.Stage = strings.TrimSpace(ev.Stage)
	ev.Scope = strings.TrimSpace(ev.Scope)
	ev.Reason = strings.TrimSpace(ev.Reason)
	ev.UpstreamURL = safeUpstreamURL(ev.UpstreamURL)
	ev.Message = strings.TrimSpace(ev.Message)
	ev.Detail = strings.TrimSpace(ev.Detail)
	if ev.Message != "" {
		ev.Message = sanitizeUpstreamErrorMessage(ev.Message)
	}

	var existing []*OpsUpstreamErrorEvent
	if v, ok := c.Get(OpsUpstreamErrorsKey); ok {
		if arr, ok := v.([]*OpsUpstreamErrorEvent); ok {
			existing = arr
		}
	}

	evCopy := ev
	existing = append(existing, &evCopy)
	existing = boundOpsUpstreamErrorsInContext(existing)
	c.Set(OpsUpstreamErrorsKey, existing)

	checkSkipMonitoringForUpstreamEvent(c, &evCopy)
}

func boundOpsUpstreamErrorsInContext(events []*OpsUpstreamErrorEvent) []*OpsUpstreamErrorEvent {
	validCount := 0
	dropped := 0
	for _, ev := range events {
		if ev == nil {
			continue
		}
		validCount++
		if ev.DroppedEarlierAttempts > 0 {
			dropped += ev.DroppedEarlierAttempts
		}
	}
	if validCount == 0 {
		return nil
	}
	keepCount := validCount
	if keepCount > opsUpstreamErrorsMaxEvents {
		dropped += keepCount - opsUpstreamErrorsMaxEvents
		keepCount = opsUpstreamErrorsMaxEvents
	}
	skip := validCount - keepCount
	bounded := make([]*OpsUpstreamErrorEvent, 0, keepCount)
	for _, ev := range events {
		if ev == nil {
			continue
		}
		ev.DroppedEarlierAttempts = 0
		if skip > 0 {
			skip--
			continue
		}
		bounded = append(bounded, ev)
	}
	if dropped > 0 {
		bounded[0].DroppedEarlierAttempts = dropped
	}
	return bounded
}

// checkSkipMonitoringForUpstreamEvent snapshots whether this attempt matches a
// skip_monitoring passthrough rule. The final failure decides whether the
// request error is hidden; an intermediate recovered attempt cannot suppress a
// later client-visible failure.
func checkSkipMonitoringForUpstreamEvent(c *gin.Context, ev *OpsUpstreamErrorEvent) {
	if ev.UpstreamStatusCode == 0 {
		return
	}

	svc := getBoundErrorPassthroughService(c)
	if svc == nil {
		return
	}

	// Use the best available body representation for keyword matching.
	// Even when body is empty, MatchRule can still match rules that only
	// specify ErrorCodes (no Keywords), so we always call it.
	body := ev.Detail
	if body == "" {
		body = ev.Message
	}

	rule := svc.MatchRule(ev.Platform, ev.UpstreamStatusCode, []byte(body))
	if rule != nil && rule.SkipMonitoring {
		ev.SkipMonitoring = true
	}
}

func marshalOpsUpstreamErrors(events []*OpsUpstreamErrorEvent) *string {
	if len(events) == 0 {
		return nil
	}
	// Ensure we always store a valid JSON value.
	raw, err := json.Marshal(events)
	if err != nil || len(raw) == 0 {
		return nil
	}
	s := string(raw)
	return &s
}

func ParseOpsUpstreamErrors(raw string) ([]*OpsUpstreamErrorEvent, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []*OpsUpstreamErrorEvent{}, nil
	}
	var out []*OpsUpstreamErrorEvent
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	for _, ev := range out {
		normalizeOpsUpstreamProxyAttribution(ev)
	}
	return out, nil
}

// normalizeOpsUpstreamErrorsJSON materializes missing proxy attribution on
// stored JSON while preserving unknown legacy keys and existing key order.
func normalizeOpsUpstreamErrorsJSON(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw, nil
	}
	if !gjson.Valid(raw) {
		return "", errors.New("upstream_errors is not valid JSON")
	}
	parsed := gjson.Parse(raw)
	if !parsed.IsArray() {
		return "", errors.New("upstream_errors is not a JSON array")
	}
	out := raw
	for i, ev := range parsed.Array() {
		if !ev.IsObject() {
			continue
		}
		prefix := strconv.Itoa(i) + "."
		proxyID := ev.Get("proxy_id")
		proxyName := strings.TrimSpace(strings.ToValidUTF8(ev.Get("proxy_name").String(), ""))
		hasValidID := proxyID.Exists() && proxyID.Type == gjson.Number && proxyID.Int() > 0
		var err error
		switch {
		case hasValidID:
			safeProxyName := sanitizeManagedOpsProxyName(proxyName)
			if proxyName != safeProxyName {
				out, err = sjson.Set(out, prefix+"proxy_name", safeProxyName)
			}
		case proxyName == opsProxyNameDirect:
			if !proxyID.Exists() || proxyID.Type != gjson.Null {
				out, err = sjson.Set(out, prefix+"proxy_id", nil)
			}
		default:
			if out, err = sjson.Set(out, prefix+"proxy_id", nil); err == nil {
				out, err = sjson.Set(out, prefix+"proxy_name", opsProxyNameUnknown)
			}
		}
		if err != nil {
			return "", err
		}
	}
	return out, nil
}

// safeUpstreamURL returns scheme + host + path from a URL, stripping query/fragment
// to avoid leaking sensitive query parameters (e.g. OAuth tokens).
func safeUpstreamURL(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed == nil || parsed.Opaque != "" || parsed.Host == "" {
		return ""
	}
	if !strings.EqualFold(parsed.Scheme, "http") && !strings.EqualFold(parsed.Scheme, "https") {
		return ""
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	return parsed.String()
}
