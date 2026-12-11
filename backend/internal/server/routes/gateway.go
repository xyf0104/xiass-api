package routes

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	pkghttputil "github.com/Wei-Shaw/sub2api/internal/pkg/httputil"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requestmodel"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// RegisterGatewayRoutes 注册 API 网关路由（Claude/OpenAI/Gemini 兼容）
func RegisterGatewayRoutes(
	r *gin.Engine,
	h *handler.Handlers,
	apiKeyAuth middleware.APIKeyAuthMiddleware,
	apiKeyService *service.APIKeyService,
	subscriptionService *service.SubscriptionService,
	opsService *service.OpsService,
	settingService *service.SettingService,
	compositeResolver *service.CompositeRouteResolver,
	cfg *config.Config,
) {
	bodyMemoryBudget := pkghttputil.NewBodyMemoryBudget(cfg.Gateway.RequestBodyMemoryBudgetBytes)
	bodyLimit := middleware.RequestBodyLimit(cfg.Gateway.MaxBodySize, bodyMemoryBudget)
	textBodyLimit := middleware.RequestBodyLimit(cfg.Gateway.TextMaxBodySize, bodyMemoryBudget)
	// Routing middleware can read the request before the endpoint handler runs.
	groupBodyLimit := func(c *gin.Context) {
		switch c.FullPath() {
		case "/v1/alpha/search", "/v1/embeddings", "/v1/systemone", "/backend-api/codex/alpha/search":
			textBodyLimit(c)
		default:
			bodyLimit(c)
		}
	}
	clientRequestID := middleware.ClientRequestID()
	opsErrorLogger := handler.OpsErrorLoggerMiddleware(opsService)
	endpointNorm := handler.InboundEndpointMiddleware()
	compositeTarget := compositeTargetPlatformMiddleware(compositeResolver)
	compositeGeminiTarget := compositeGeminiTargetPlatformMiddleware(compositeResolver)
	apiKeyGroupRouting := h.Gateway.APIKeyGroupRouting()

	// 未分组 Key 拦截中间件（按协议格式区分错误响应）
	requireGroupAnthropic := middleware.RequireGroupAssignment(settingService, middleware.AnthropicErrorWriter)
	requireGroupGoogle := middleware.RequireGroupAssignment(settingService, middleware.GoogleErrorWriter)
	// 分组级模型白名单必须位于 API Key 鉴权之后、Composite 改写之前，
	// 这样校验的是客户端公开模型名，而不是被路由改写后的上游模型名。
	groupModelAllowlist := middleware.GroupModelAllowlist()
	rejectConflictingFields := middleware.RejectConflictingRequestFields()

	countTokensHandler := func(c *gin.Context) {
		switch getGroupPlatform(c) {
		case service.PlatformOpenAI:
			h.OpenAIGateway.CountTokens(c)
		case service.PlatformGrok:
			h.OpenAIGateway.GrokCountTokens(c)
		default:
			h.Gateway.CountTokens(c)
		}
	}
	modelsHandler := func(c *gin.Context) {
		if c.Query("client_version") != "" || strings.EqualFold(strings.TrimSpace(c.Query("format")), "codex") {
			dispatchCodexModelsGateway(c, h.OpenAIGateway.CodexModels, h.Gateway.CodexModels)
			return
		}
		h.Gateway.Models(c)
	}
	isOpenAIOnlyEndpointGatewayPlatform := func(c *gin.Context) bool {
		return getGroupPlatform(c) == service.PlatformOpenAI
	}
	imagesHandler := func(c *gin.Context) {
		switch getGroupPlatform(c) {
		case service.PlatformOpenAI:
			h.OpenAIGateway.Images(c)
		case service.PlatformGrok:
			h.OpenAIGateway.GrokImages(c)
		default:
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusNotFound, gin.H{
				"error": gin.H{
					"type":    "not_found_error",
					"message": "Images API is not supported for this platform",
				},
			})
		}
	}
	videoGenerationHandler := func(c *gin.Context) {
		// Video status/content lookups below already allow Composite groups; keep
		// task creation aligned so composite keys that route to Grok accounts can
		// submit video generation jobs.
		if platform := getGroupPlatform(c); platform == service.PlatformGrok || platform == service.PlatformComposite {
			h.OpenAIGateway.GrokVideoGeneration(c)
			return
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Videos API is not supported for this platform",
			},
		})
	}
	videoStatusHandler := func(c *gin.Context) {
		// Video status requests do not carry a model, so composite groups cannot
		// be resolved by compositeTargetPlatformMiddleware. Route them through
		// the Grok handler and let scheduler/account selection enforce capacity.
		if getGroupPlatform(c) == service.PlatformGrok || getGroupPlatform(c) == service.PlatformComposite {
			h.OpenAIGateway.GrokVideoStatus(c)
			return
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Videos API is not supported for this platform",
			},
		})
	}
	videoContentHandler := func(c *gin.Context) {
		// Video content requests do not carry a model, so composite groups cannot
		// be resolved by compositeTargetPlatformMiddleware. Route them through
		// the Grok handler just like video status lookups.
		if getGroupPlatform(c) == service.PlatformGrok || getGroupPlatform(c) == service.PlatformComposite {
			h.OpenAIGateway.GrokVideoContent(c)
			return
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{
			"error": gin.H{
				"type":    "not_found_error",
				"message": "Videos API is not supported for this platform",
			},
		})
	}
	videoEditHandler := func(c *gin.Context) {
		if getGroupPlatform(c) == service.PlatformGrok {
			h.OpenAIGateway.GrokVideoEdit(c)
			return
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Videos API is not supported for this platform"}})
	}
	videoExtensionHandler := func(c *gin.Context) {
		if getGroupPlatform(c) == service.PlatformGrok {
			h.OpenAIGateway.GrokVideoExtension(c)
			return
		}
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "Videos API is not supported for this platform"}})
	}
	// /responses/*subpath 的子路径会被转发到上游同名端点之后，因此在入口就拒掉
	// 不可转发的子路径，不让它进入调度与转发流程。可转发的判定见
	// service.IsForwardableOpenAIResponsesRequestPath 及 upstream_path_guard.go。
	guardResponsesSubpath := func(next gin.HandlerFunc) gin.HandlerFunc {
		return func(c *gin.Context) {
			if !service.IsForwardableOpenAIResponsesRequestPath(c) {
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalPolicyDenied)
				c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
					"error": gin.H{
						"type":    "not_found_error",
						"message": "Unsupported responses subpath",
					},
				})
				return
			}
			if service.IsOpenAIResponsesInputTokensRequestPath(c) {
				if isOpenAIResponsesCompatibleGatewayPlatform(c) {
					h.OpenAIGateway.ResponsesInputTokens(c)
					return
				}
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
				c.AbortWithStatusJSON(http.StatusNotFound, gin.H{
					"error": gin.H{
						"type":    "not_found_error",
						"message": "Responses input_tokens is not supported for this platform",
					},
				})
				return
			}
			next(c)
		}
	}

	// API网关（Claude API兼容）
	gateway := r.Group("/v1")
	gateway.Use(groupBodyLimit)
	gateway.Use(clientRequestID)
	gateway.Use(opsErrorLogger)
	gateway.Use(endpointNorm)
	gateway.Use(gin.HandlerFunc(apiKeyAuth))
	gateway.GET("/sub2api/billing", h.Gateway.KeyBillingInfo)
	gateway.Use(apiKeyGroupRouting)
	gateway.Use(groupModelAllowlist)
	gateway.Use(rejectConflictingFields)
	gateway.Use(compositeTarget)
	gateway.Use(requireGroupAnthropic)
	{
		// /v1/messages: auto-route based on group platform
		gateway.POST("/messages", func(c *gin.Context) {
			dispatchOpenAICompatibleGateway(c, h.OpenAIGateway.Messages, h.Gateway.Messages)
		})
		// /v1/messages/count_tokens: OpenAI bridges upstream, Grok estimates
		// locally, and Anthropic-compatible platforms retain their existing path.
		gateway.POST("/messages/count_tokens", countTokensHandler)
		gateway.POST("/systemone", h.Gateway.SystemOne)
		// Codex CLI / Codex app refresh their model picker from the provider's
		// /models endpoint with client_version (client negotiation) or
		// format=codex (automatic download catalog). Other clients keep the
		// OpenAI-style list.
		gateway.GET("/models", modelsHandler)
		gateway.GET("/models/:model", h.Gateway.Models)
		gateway.GET("/usage", h.Gateway.Usage)
		gateway.POST("/live", h.OpenAIGateway.Live)
		gateway.GET("/live/:call_id", h.OpenAIGateway.LiveSideband)
		// OpenAI Responses API: auto-route based on group platform
		gateway.POST("/responses", func(c *gin.Context) {
			dispatchOpenAICompatibleGateway(c, h.OpenAIGateway.Responses, h.Gateway.Responses)
		})
		gateway.POST("/responses/*subpath", guardResponsesSubpath(func(c *gin.Context) {
			dispatchOpenAICompatibleGateway(c, h.OpenAIGateway.Responses, h.Gateway.Responses)
		}))
		gateway.POST("/alpha/search", h.OpenAIGateway.AlphaSearch)
		gateway.GET("/responses", func(c *gin.Context) {
			h.OpenAIGateway.ResponsesWebSocket(c)
		})
		// OpenAI Chat Completions API: auto-route based on group platform
		gateway.POST("/chat/completions", func(c *gin.Context) {
			dispatchOpenAICompatibleGateway(c, h.OpenAIGateway.ChatCompletions, h.Gateway.ChatCompletions)
		})
		gateway.POST("/embeddings", func(c *gin.Context) {
			if !isOpenAIOnlyEndpointGatewayPlatform(c) {
				service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
				c.JSON(http.StatusNotFound, gin.H{
					"error": gin.H{
						"type":    "not_found_error",
						"message": "Embeddings API is not supported for this platform",
					},
				})
				return
			}
			h.OpenAIGateway.Embeddings(c)
		})
		gateway.POST("/images/generations", imagesHandler)
		gateway.POST("/images/edits", imagesHandler)
		gateway.POST("/images/generations/async", h.AsyncImage.Submit)
		gateway.POST("/images/edits/async", h.AsyncImage.Submit)
		gateway.GET("/images/tasks/:task_id", h.AsyncImage.Get)
		gateway.POST("/images/batches", h.BatchImage.Submit)
		gateway.GET("/images/batches", h.BatchImage.List)
		gateway.GET("/images/batches/models", h.BatchImage.Models)
		gateway.GET("/images/batches/:id", h.BatchImage.Get)
		gateway.GET("/images/batches/:id/items", h.BatchImage.Items)
		gateway.GET("/images/batches/:id/items/:custom_id/content", h.BatchImage.ItemContent)
		gateway.GET("/images/batches/:id/download", h.BatchImage.Download)
		gateway.POST("/images/batches/:id/cancel", h.BatchImage.Cancel)
		gateway.DELETE("/images/batches/:id", h.BatchImage.DeleteRecord)
		gateway.DELETE("/images/batches/:id/outputs", h.BatchImage.DeleteOutputs)
		gateway.POST("/videos/generations", videoGenerationHandler)
		gateway.POST("/videos/edits", videoEditHandler)
		gateway.POST("/videos/extensions", videoExtensionHandler)
		gateway.GET("/videos/:request_id", videoStatusHandler)
		gateway.GET("/videos/:request_id/content", videoContentHandler)
	}

	// Gemini 原生 API 兼容层（Gemini SDK/CLI 直连）
	gemini := r.Group("/v1beta")
	gemini.Use(bodyLimit)
	gemini.Use(clientRequestID)
	gemini.Use(opsErrorLogger)
	gemini.Use(endpointNorm)
	gemini.Use(middleware.APIKeyAuthWithSubscriptionGoogle(apiKeyService, subscriptionService, cfg))
	gemini.Use(apiKeyGroupRouting)
	gemini.Use(groupModelAllowlist)
	gemini.Use(rejectConflictingFields)
	gemini.Use(compositeGeminiTarget)
	gemini.Use(requireGroupGoogle)
	{
		gemini.GET("/models", h.Gateway.GeminiV1BetaListModels)
		gemini.GET("/models/:model", h.Gateway.GeminiV1BetaGetModel)
		// Gin treats ":" as a param marker, but Gemini uses "{model}:{action}" in the same segment.
		gemini.POST("/models/*modelAction", h.Gateway.GeminiV1BetaModels)
		gemini.POST("/cachedContents", h.Gateway.GeminiCachedContentsCreate)
		gemini.GET("/cachedContents", h.Gateway.GeminiCachedContentsList)
		gemini.GET("/cachedContents/:cacheID", h.Gateway.GeminiCachedContentsGet)
		gemini.PATCH("/cachedContents/:cacheID", h.Gateway.GeminiCachedContentsPatch)
		gemini.DELETE("/cachedContents/:cacheID", h.Gateway.GeminiCachedContentsDelete)
	}

	// OpenAI Responses API（不带v1前缀的别名）— auto-route based on group platform
	responsesHandler := func(c *gin.Context) {
		dispatchOpenAICompatibleGateway(c, h.OpenAIGateway.Responses, h.Gateway.Responses)
	}
	rootRoute := func(method, path string, limit gin.HandlerFunc, handler gin.HandlerFunc) {
		r.Handle(method, path, limit, clientRequestID, opsErrorLogger, endpointNorm, gin.HandlerFunc(apiKeyAuth), apiKeyGroupRouting, groupModelAllowlist, rejectConflictingFields, compositeTarget, requireGroupAnthropic, handler)
	}
	rootRoute(http.MethodPost, "/responses", bodyLimit, responsesHandler)
	rootRoute(http.MethodPost, "/responses/*subpath", bodyLimit, guardResponsesSubpath(responsesHandler))
	rootRoute(http.MethodPost, "/alpha/search", textBodyLimit, h.OpenAIGateway.AlphaSearch)
	rootRoute(http.MethodGet, "/responses", bodyLimit, func(c *gin.Context) {
		h.OpenAIGateway.ResponsesWebSocket(c)
	})
	rootRoute(http.MethodGet, "/models", bodyLimit, modelsHandler)
	rootRoute(http.MethodGet, "/models/:model", bodyLimit, h.Gateway.Models)
	rootRoute(http.MethodPost, "/messages/count_tokens", bodyLimit, countTokensHandler)
	rootNotSupported := func(c *gin.Context) {
		service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
		c.JSON(http.StatusNotFound, gin.H{"error": gin.H{"type": "not_found_error", "message": "This endpoint is not supported by the current gateway build"}})
	}
	// Keep the legacy root aliases registered even when the optional upstream
	// voice/realtime handlers are not compiled into this XIASS build. Registration
	// is important because the model allowlist must reject an invalid model before
	// the endpoint capability response is produced.
	rootRoute(http.MethodPost, "/tts", bodyLimit, rootNotSupported)
	rootRoute(http.MethodPost, "/stt", bodyLimit, rootNotSupported)
	rootRoute(http.MethodGet, "/realtime", bodyLimit, rootNotSupported)
	rootRoute(http.MethodGet, "/custom-voices", bodyLimit, rootNotSupported)
	rootRoute(http.MethodGet, "/custom-voices/:voice_id", bodyLimit, rootNotSupported)
	rootRoute(http.MethodGet, "/custom-voices/:voice_id/audio", bodyLimit, rootNotSupported)
	codexDirect := r.Group("/backend-api/codex")
	codexDirect.Use(groupBodyLimit, clientRequestID, opsErrorLogger, endpointNorm, gin.HandlerFunc(apiKeyAuth), apiKeyGroupRouting, groupModelAllowlist, rejectConflictingFields, compositeTarget, requireGroupAnthropic)
	{
		codexDirect.POST("/realtime/calls", h.OpenAIGateway.Live)
		codexDirect.GET("/:call_id", h.OpenAIGateway.LiveSideband)
		codexDirect.POST("/responses", responsesHandler)
		codexDirect.POST("/responses/*subpath", guardResponsesSubpath(responsesHandler))
		codexDirect.POST("/alpha/search", h.OpenAIGateway.AlphaSearch)
		codexDirect.GET("/responses", func(c *gin.Context) {
			h.OpenAIGateway.ResponsesWebSocket(c)
		})
		codexDirect.GET("/models", func(c *gin.Context) {
			dispatchCodexModelsGateway(c, h.OpenAIGateway.CodexModels, h.Gateway.CodexModels)
		})
	}
	// OpenAI Chat Completions API（不带v1前缀的别名）— auto-route based on group platform
	rootRoute(http.MethodPost, "/chat/completions", bodyLimit, func(c *gin.Context) {
		dispatchOpenAICompatibleGateway(c, h.OpenAIGateway.ChatCompletions, h.Gateway.ChatCompletions)
	})
	rootRoute(http.MethodPost, "/embeddings", textBodyLimit, func(c *gin.Context) {
		if !isOpenAIOnlyEndpointGatewayPlatform(c) {
			service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalFeatureGate)
			c.JSON(http.StatusNotFound, gin.H{
				"error": gin.H{
					"type":    "not_found_error",
					"message": "Embeddings API is not supported for this platform",
				},
			})
			return
		}
		h.OpenAIGateway.Embeddings(c)
	})
	rootRoute(http.MethodPost, "/images/generations", bodyLimit, imagesHandler)
	rootRoute(http.MethodPost, "/images/edits", bodyLimit, imagesHandler)
	rootRoute(http.MethodPost, "/images/generations/async", bodyLimit, h.AsyncImage.Submit)
	rootRoute(http.MethodPost, "/images/edits/async", bodyLimit, h.AsyncImage.Submit)
	rootRoute(http.MethodGet, "/images/tasks/:task_id", bodyLimit, h.AsyncImage.Get)
	rootRoute(http.MethodPost, "/videos/generations", bodyLimit, videoGenerationHandler)
	rootRoute(http.MethodPost, "/videos/edits", bodyLimit, videoEditHandler)
	rootRoute(http.MethodPost, "/videos/extensions", bodyLimit, videoExtensionHandler)
	rootRoute(http.MethodGet, "/videos/:request_id", bodyLimit, videoStatusHandler)
	rootRoute(http.MethodGet, "/videos/:request_id/content", bodyLimit, videoContentHandler)

	// Antigravity 模型列表
	rootRoute(http.MethodGet, "/antigravity/models", bodyLimit, h.Gateway.AntigravityModels)

	// Antigravity 专用路由（仅使用 antigravity 账户，不混合调度）
	antigravityV1 := r.Group("/antigravity/v1")
	antigravityV1.Use(bodyLimit)
	antigravityV1.Use(clientRequestID)
	antigravityV1.Use(opsErrorLogger)
	antigravityV1.Use(endpointNorm)
	antigravityV1.Use(middleware.ForcePlatform(service.PlatformAntigravity))
	antigravityV1.Use(gin.HandlerFunc(apiKeyAuth))
	antigravityV1.Use(apiKeyGroupRouting)
	antigravityV1.Use(groupModelAllowlist)
	antigravityV1.Use(rejectConflictingFields)
	antigravityV1.Use(requireGroupAnthropic)
	{
		antigravityV1.POST("/messages", h.Gateway.Messages)
		antigravityV1.POST("/messages/count_tokens", h.Gateway.CountTokens)
		antigravityV1.GET("/models", h.Gateway.AntigravityModels)
		antigravityV1.GET("/usage", h.Gateway.Usage)
	}

	antigravityV1Beta := r.Group("/antigravity/v1beta")
	antigravityV1Beta.Use(bodyLimit)
	antigravityV1Beta.Use(clientRequestID)
	antigravityV1Beta.Use(opsErrorLogger)
	antigravityV1Beta.Use(endpointNorm)
	antigravityV1Beta.Use(middleware.ForcePlatform(service.PlatformAntigravity))
	antigravityV1Beta.Use(middleware.APIKeyAuthWithSubscriptionGoogle(apiKeyService, subscriptionService, cfg))
	antigravityV1Beta.Use(apiKeyGroupRouting)
	antigravityV1Beta.Use(groupModelAllowlist)
	antigravityV1Beta.Use(rejectConflictingFields)
	antigravityV1Beta.Use(requireGroupGoogle)
	{
		antigravityV1Beta.GET("/models", h.Gateway.GeminiV1BetaListModels)
		antigravityV1Beta.GET("/models/:model", h.Gateway.GeminiV1BetaGetModel)
		antigravityV1Beta.POST("/models/*modelAction", h.Gateway.GeminiV1BetaModels)
	}

}

func dispatchCodexModelsGateway(c *gin.Context, openAIHandler, generatedHandler gin.HandlerFunc) {
	if getGroupPlatform(c) == service.PlatformOpenAI {
		openAIHandler(c)
		return
	}
	generatedHandler(c)
}

// getGroupPlatform extracts the group platform from the API Key stored in context.
func getGroupPlatform(c *gin.Context) string {
	apiKey, ok := middleware.GetAPIKeyFromContext(c)
	if !ok || apiKey.Group == nil {
		return ""
	}
	if apiKey.Group.Platform == service.PlatformComposite {
		if platform, ok := service.ResolvedTargetPlatformFromContext(c.Request.Context()); ok {
			return platform
		}
	}
	return apiKey.Group.Platform
}

// isOpenAICompatibleGatewayFamilyPlatform 报告单个平台是否经 OpenAI 网关转发
// （openai、grok 与多协议 API Key 供应商，见平台清单）。
func isOpenAICompatibleGatewayFamilyPlatform(platform string) bool {
	return domain.UsesOpenAIGateway(platform)
}

// compositePoolCandidatePlatforms 返回 composite 账号池请求的候选平台集合；
// 非池请求（未写池候选）返回 false。与 service pool 语义一致：已有明确
// resolved endpoint pin（如 Gemini fallback、显式 single 决策）时按 single
// 处理——候选数据保留在 ctx 但不作为活跃池。
func compositePoolCandidatePlatforms(c *gin.Context) ([]string, bool) {
	if c == nil || c.Request == nil {
		return nil, false
	}
	if _, resolved := service.ResolvedTargetPlatformFromContext(c.Request.Context()); resolved {
		return nil, false
	}
	candidates := service.CompositeCandidatePlatformsFromContext(c.Request.Context())
	if len(candidates) == 0 {
		return nil, false
	}
	return candidates, true
}

// writeCompositeRouteAdmissionError 按实际入站 endpoint 选择错误信封：
// messages 系列（Anthropic 协议入口）沿用 {"type":"error","error":{...}}，
// 其余 OpenAI 端点沿用 {"error":{...}}，随后 Abort。
func writeCompositeRouteAdmissionError(c *gin.Context, status int, message string) {
	service.MarkOpsClientBusinessLimited(c, service.OpsClientBusinessLimitedReasonLocalModelConfiguration)
	envelope := gin.H{"error": gin.H{"type": "invalid_request_error", "message": message}}
	if c.Request != nil && c.Request.URL != nil && strings.Contains(c.Request.URL.Path, "/messages") {
		envelope = gin.H{"type": "error", "error": gin.H{"type": "invalid_request_error", "message": message}}
	}
	c.JSON(status, envelope)
	c.Abort()
}

// isCompositeOpenAIFamilyPool 报告账号池候选是否全部属于 OpenAI 兼容族。
// 池的 handler 家族只由族归属决定，与池大小无关。
func isCompositeOpenAIFamilyPool(candidates []string) bool {
	if len(candidates) == 0 {
		return false
	}
	for _, platform := range candidates {
		if !isOpenAICompatibleGatewayFamilyPlatform(platform) {
			return false
		}
	}
	return true
}

// isOpenAIResponsesCompatibleGatewayPlatform 报告请求是否应进入 OpenAI 兼容族
// handler。账号池请求没有单一目标平台：池候选全部属于兼容族才进入，混入其他
// 族的池返回 false 落通用网关（generic handler 按选中账号的协议能力分发，
// 不再显式拒绝），不允许按池大小或猜测选族。
func isOpenAIResponsesCompatibleGatewayPlatform(c *gin.Context) bool {
	if candidates, ok := compositePoolCandidatePlatforms(c); ok {
		return isCompositeOpenAIFamilyPool(candidates)
	}
	return isOpenAICompatibleGatewayFamilyPlatform(getGroupPlatform(c))
}

// dispatchOpenAICompatibleGateway 把文本端点（messages/responses/chat
// completions）路由进 OpenAI 兼容族：账号池候选全部属于兼容族 → OpenAI 网关；
// 其余（跨族池 / 全原生协议族池）落通用网关——generic handler 在池激活时按
// 选中账号的协议能力分发转发，不信任「一定有 anthropic 能力」；单目标沿用
// 既有族判断落通用网关。
func dispatchOpenAICompatibleGateway(c *gin.Context, openAIHandler, genericHandler gin.HandlerFunc) {
	if candidates, ok := compositePoolCandidatePlatforms(c); ok {
		if isCompositeOpenAIFamilyPool(candidates) {
			openAIHandler(c)
			return
		}
		genericHandler(c)
		return
	}
	if isOpenAICompatibleGatewayFamilyPlatform(getGroupPlatform(c)) {
		openAIHandler(c)
		return
	}
	genericHandler(c)
}

// dispatchOpenAICompatibleCountTokens 沿用 count_tokens 的既有语义：openai 与
// 国产兼容供应商走 OpenAI CountTokens，grok 走本地估算；账号池候选全部属于
// 兼容族时进入 OpenAI CountTokens（沿用其原有端点能力/不支持语义），其余池落
// 通用 CountTokens（generic 链路对不可计数账号按排除重选处理）。
func dispatchOpenAICompatibleCountTokens(c *gin.Context, compatibleHandler, grokHandler, genericHandler gin.HandlerFunc) {
	if candidates, ok := compositePoolCandidatePlatforms(c); ok {
		if isCompositeOpenAIFamilyPool(candidates) {
			compatibleHandler(c)
			return
		}
		genericHandler(c)
		return
	}
	switch platform := getGroupPlatform(c); {
	case platform == service.PlatformGrok:
		grokHandler(c)
	case isOpenAICompatibleGatewayFamilyPlatform(platform):
		compatibleHandler(c)
	default:
		genericHandler(c)
	}
}

func compositeTargetPlatformMiddleware(resolver *service.CompositeRouteResolver) gin.HandlerFunc {
	if resolver == nil {
		resolver = service.NewCompositeRouteResolver(nil)
	}
	return func(c *gin.Context) {
		apiKey, ok := middleware.GetAPIKeyFromContext(c)
		if !ok || apiKey == nil || apiKey.Group == nil || apiKey.Group.Platform != service.PlatformComposite {
			c.Next()
			return
		}
		if c.Request == nil || c.Request.Method == http.MethodGet {
			c.Next()
			return
		}

		body, err := pkghttputil.ReadRequestBodyWithPrealloc(c.Request)
		if err != nil {
			middleware.AbortWithRequestBodyReadFailure(c, "composite_target", err)
			return
		}

		routePath := c.FullPath()
		model := requestmodel.FromBodyForRoute(routePath, c.GetHeader("Content-Type"), body)
		if model != "" {
			endpoint := compositeRouteEndpointForPath(c.Request.URL.Path)
			decision, err := resolver.Resolve(c.Request.Context(), apiKey.Group.ID, model, endpoint)
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"type": "server_error", "message": "Failed to resolve composite model route"}})
				c.Abort()
				return
			}
			if decision.Matched {
				if endpoint == service.CompositeRouteEndpointResponses && decision.TargetPlatform == "" && len(decision.CandidatePlatforms) > 0 {
					feature := ""
					switch {
					case strings.TrimSpace(gjson.GetBytes(body, "previous_response_id").String()) != "":
						feature = "previous_response_id"
					case service.IsOpenAIResponsesCompactPath(c):
						feature = "/responses/compact"
					case service.IsOpenAIResponsesInputTokensRequestPath(c):
						feature = "/responses/input_tokens"
					case service.HasCompactionTriggerInInput(body):
						feature = "compaction_trigger"
					}
					if feature != "" {
						candidates := make([]string, 0, len(decision.CandidatePlatforms))
						for _, platform := range decision.CandidatePlatforms {
							if isOpenAICompatibleGatewayFamilyPlatform(platform) {
								candidates = append(candidates, platform)
							}
						}
						if len(candidates) == 0 {
							writeCompositeRouteAdmissionError(c, http.StatusBadRequest, feature+" requires an OpenAI-compatible account")
							return
						}
						decision.CandidatePlatforms = candidates
					}
				}
				c.Request = c.Request.WithContext(service.WithCompositeRouteDecision(c.Request.Context(), decision))
				if upstreamModel := strings.TrimSpace(decision.UpstreamModel); upstreamModel != "" && upstreamModel != model && json.Valid(body) {
					if _, modelPath := requestmodel.JSONModelPathForRoute(routePath, body); modelPath != "" {
						body = service.RewriteCompositeRequestModel(body, modelPath, upstreamModel)
					}
				}
			} else if isCompositeTextModelEndpoint(endpoint) {
				response := gin.H{"error": gin.H{
					"type":    "invalid_request_error",
					"message": "Model " + model + " is not available in this composite group",
				}}
				if endpoint == service.CompositeRouteEndpointMessages {
					response["type"] = "error"
				}
				c.JSON(http.StatusBadRequest, response)
				c.Abort()
				return
			}
		}
		resetRequestBody(c, body)
		c.Next()
	}
}

func compositeGeminiTargetPlatformMiddleware(resolver *service.CompositeRouteResolver) gin.HandlerFunc {
	if resolver == nil {
		resolver = service.NewCompositeRouteResolver(nil)
	}
	return func(c *gin.Context) {
		apiKey, ok := middleware.GetAPIKeyFromContext(c)
		if ok && apiKey != nil && apiKey.Group != nil && apiKey.Group.Platform == service.PlatformComposite {
			model := compositeGeminiModelFromParams(c)
			if model != "" {
				decision, err := resolver.Resolve(c.Request.Context(), apiKey.Group.ID, model, service.CompositeRouteEndpointGemini)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": gin.H{"type": "server_error", "message": "Failed to resolve composite model route"}})
					c.Abort()
					return
				}
				if decision.Matched {
					if narrowed, ok := narrowCompositeDecisionForGeminiEndpoint(decision); ok {
						c.Request = c.Request.WithContext(service.WithCompositeRouteDecision(c.Request.Context(), narrowed))
					}
				}
			}
			if _, resolved := service.ResolvedTargetPlatformFromContext(c.Request.Context()); !resolved {
				c.Request = c.Request.WithContext(service.WithResolvedTargetPlatform(c.Request.Context(), service.PlatformGemini))
			}
		}
		c.Next()
	}
}

// Account-derived decisions for Gemini endpoints can only select native Gemini backends.
func narrowCompositeDecisionForGeminiEndpoint(decision service.CompositeRouteDecision) (service.CompositeRouteDecision, bool) {
	if decision.Source != service.CompositeRouteSourceAccount && decision.Source != service.CompositeRouteSourceAccountPool {
		return decision, true
	}
	isGeminiCapable := func(platform string) bool {
		return platform == service.PlatformGemini || platform == service.PlatformAntigravity
	}
	if target := strings.TrimSpace(decision.TargetPlatform); target != "" {
		if !isGeminiCapable(target) {
			return service.CompositeRouteDecision{}, false
		}
		return decision, true
	}
	narrowed := make([]string, 0, len(decision.CandidatePlatforms))
	for _, platform := range decision.CandidatePlatforms {
		if isGeminiCapable(platform) {
			narrowed = append(narrowed, platform)
		}
	}
	if len(narrowed) == 0 {
		return service.CompositeRouteDecision{}, false
	}
	decision.Source = service.CompositeRouteSourceAccount
	if len(narrowed) == 1 {
		decision.TargetPlatform = narrowed[0]
	} else {
		decision.TargetPlatform = service.PlatformGemini
	}
	decision.CandidatePlatforms = nil
	if strings.TrimSpace(decision.UpstreamModel) == "" {
		decision.UpstreamModel = decision.PublicModel
	}
	return decision, true
}

func compositeGeminiModelFromParams(c *gin.Context) string {
	if c == nil {
		return ""
	}
	if model := strings.TrimSpace(c.Param("model")); model != "" {
		return model
	}
	modelAction := strings.TrimPrefix(strings.TrimSpace(c.Param("modelAction")), "/")
	if modelAction == "" {
		return ""
	}
	if idx := strings.LastIndex(modelAction, ":"); idx >= 0 {
		return strings.TrimSpace(modelAction[:idx])
	}
	return modelAction
}

func resetRequestBody(c *gin.Context, body []byte) {
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	c.Request.ContentLength = int64(len(body))
	c.Request.Header.Set("Content-Length", strconv.Itoa(len(body)))
}

func compositeRouteEndpointForPath(path string) string {
	switch {
	case strings.Contains(path, "/messages/count_tokens"):
		return service.CompositeRouteEndpointCountTokens
	case strings.Contains(path, "/messages"):
		return service.CompositeRouteEndpointMessages
	case strings.Contains(path, "/responses"),
		strings.Contains(path, "/alpha/search"),
		strings.Contains(path, "/realtime/calls"),
		strings.HasSuffix(strings.TrimRight(path, "/"), "/live"):
		return service.CompositeRouteEndpointResponses
	case strings.Contains(path, "/chat/completions"):
		return service.CompositeRouteEndpointChatCompletions
	case strings.Contains(path, "/embeddings"):
		return service.CompositeRouteEndpointEmbeddings
	case strings.Contains(path, "/images/"):
		return service.CompositeRouteEndpointImages
	case strings.Contains(path, "/v1beta/"):
		return service.CompositeRouteEndpointGemini
	default:
		return service.CompositeRouteEndpointAny
	}
}

func isCompositeTextModelEndpoint(endpoint string) bool {
	switch endpoint {
	case service.CompositeRouteEndpointMessages,
		service.CompositeRouteEndpointResponses,
		service.CompositeRouteEndpointChatCompletions:
		return true
	default:
		return false
	}
}
