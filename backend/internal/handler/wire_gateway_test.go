package handler

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestProvideGatewayHandlerInjectsDelegatedAndCacheDependencies(t *testing.T) {
	coordinator := &securityaudit.Coordinator{}
	cache := &service.GeminiCachedContentService{}
	openAI := &OpenAIGatewayHandler{}

	h := ProvideGatewayHandler(
		nil, nil, nil, nil, nil, nil, nil, nil,
		nil, nil, nil, nil, nil, nil, nil,
		coordinator, cache, openAI,
	)

	require.Same(t, coordinator, h.securityAuditCoordinator)
	require.Same(t, cache, h.geminiCachedContentService)
	require.Same(t, openAI, h.openAIHandler)
	require.NotNil(t, h.concurrencyHelper)
}
