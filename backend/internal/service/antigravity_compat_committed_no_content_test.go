package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestAntigravityCompatCommittedNoContent(t *testing.T) {
	for _, protocol := range []string{"responses", "chat"} {
		for _, outcome := range []string{"empty after keepalive", "timeout after keepalive", "empty before keepalive"} {
			t.Run(protocol+"/"+outcome, func(t *testing.T) {
				svc := newAntigravityCompatService(config.GatewayConfig{MaxLineSize: defaultMaxLineSize}, nil)
				c, recorder := newAntigravityCompatContext(http.MethodPost, "/v1/responses", nil)
				notifier := &antigravityCompatNotifyingWriter{ResponseWriter: c.Writer, wrote: make(chan struct{}, 1)}
				c.Writer = notifier
				reader, pipeWriter := io.Pipe()
				defer func() { _ = reader.Close() }()
				defer func() { _ = pipeWriter.Close() }()
				resp := &http.Response{StatusCode: http.StatusOK, Body: reader}
				var adapter antigravityCompatStreamAdapter = newAntigravityResponsesStreamAdapter("test-model", nil)
				if protocol == "chat" {
					adapter = newAntigravityChatStreamAdapter("test-model", false)
				}
				interval, maxWait := 10*time.Millisecond, time.Second
				switch outcome {
				case "empty before keepalive":
					interval = time.Second
				case "timeout after keepalive":
					maxWait = 100 * time.Millisecond
				}
				done := make(chan error, 1)
				go func() {
					_, err := svc.handleAntigravityCompatStreamWithKeepaliveInterval(c, resp, time.Now(), "test-model", adapter, "test", interval, maxWait)
					done <- err
				}()
				if outcome != "empty before keepalive" {
					select {
					case <-notifier.wrote:
					case <-time.After(time.Second):
						t.Fatal("no pre-content keepalive")
					}
				}
				if outcome != "timeout after keepalive" {
					require.NoError(t, pipeWriter.Close())
				}
				var err error
				select {
				case err = <-done:
				case <-time.After(2 * time.Second):
					t.Fatal("compat stream handler did not return")
				}
				require.Error(t, err)
				if outcome == "empty before keepalive" {
					var failoverErr *UpstreamFailoverError
					require.ErrorAs(t, err, &failoverErr)
					require.False(t, IsAntigravityCompatCommittedNoContent(err))
					require.Empty(t, recorder.Body.String())
				} else {
					require.True(t, IsAntigravityCompatCommittedNoContent(err), "got %v", err)
					require.True(t, IsResponseCommitted(c))
					require.Contains(t, recorder.Body.String(), ": ping\n\n")
				}
			})
		}
	}
}

func TestAntigravityCompatFinishCommittedNoContent(t *testing.T) {
	c, _ := newAntigravityCompatContext(http.MethodPost, "/v1/responses", nil)
	writer := newAntigravityClientWriter(c.Writer, c.Writer, "test")
	session := newAntigravityCompatStreamSession("test-model", time.Now(), time.Now(), newAntigravityResponsesStreamAdapter("test-model", nil), writer)
	session.preContentKeepaliveSent = true
	_, err := session.finish(c)
	require.True(t, IsAntigravityCompatCommittedNoContent(err), "got %v", err)
}

func TestReleaseStickySessionAfterCommittedNoContent(t *testing.T) {
	ctx := context.Background()
	groupID := int64(10)
	committed := newAntigravityCompatCommittedNoContentError("empty Antigravity compatibility stream after keepalive")

	t.Run("unbinds the session from the account that failed", func(t *testing.T) {
		cache := &stubGatewayCache{sessionBindings: map[string]int64{"sess": 5}}
		svc := &GatewayService{cache: cache}
		require.True(t, svc.ReleaseStickySessionAfterCommittedNoContent(ctx, &groupID, "sess", 5, committed))
		_, bound := cache.sessionBindings["sess"]
		require.False(t, bound)
	})
	t.Run("keeps a binding that already moved to another account", func(t *testing.T) {
		cache := &stubGatewayCache{sessionBindings: map[string]int64{"sess": 6}}
		svc := &GatewayService{cache: cache}
		require.False(t, svc.ReleaseStickySessionAfterCommittedNoContent(ctx, &groupID, "sess", 5, committed))
		require.Equal(t, int64(6), cache.sessionBindings["sess"])
	})
	t.Run("ignores other errors", func(t *testing.T) {
		cache := &stubGatewayCache{sessionBindings: map[string]int64{"sess": 5}}
		svc := &GatewayService{cache: cache}
		require.False(t, svc.ReleaseStickySessionAfterCommittedNoContent(ctx, &groupID, "sess", 5, errors.New("stream data interval timeout")))
		require.Equal(t, int64(5), cache.sessionBindings["sess"])
	})
	t.Run("no session hash is a no-op", func(t *testing.T) {
		cache := &stubGatewayCache{sessionBindings: map[string]int64{"sess": 5}}
		svc := &GatewayService{cache: cache}
		require.False(t, svc.ReleaseStickySessionAfterCommittedNoContent(ctx, &groupID, "", 5, committed))
		require.Equal(t, int64(5), cache.sessionBindings["sess"])
	})
}
