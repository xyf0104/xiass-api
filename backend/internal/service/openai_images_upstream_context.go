package service

import (
	"context"
	"sync"
	"time"
)

// Keep reading late usage after the client disconnects, with a total drain
// budget that starts on disconnect. Live clients retain their full stream time.
func detachOpenAIImagesUpstreamContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	if timeout <= 0 {
		timeout = 900 * time.Second
	}
	var mu sync.Mutex
	var timer *time.Timer
	closed := false
	stop := context.AfterFunc(parent, func() {
		mu.Lock()
		defer mu.Unlock()
		if !closed {
			timer = time.AfterFunc(timeout, cancel)
		}
	})
	return ctx, func() {
		stop()
		mu.Lock()
		closed = true
		if timer != nil {
			timer.Stop()
		}
		mu.Unlock()
	}
}
