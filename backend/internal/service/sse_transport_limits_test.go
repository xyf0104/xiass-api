package service

import (
	"bufio"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestSSEQueueBudgetBackpressureAndCancellation(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.SSEQueueMaxBytes = 8
	budget := newSSEQueueBudget(cfg)
	done := make(chan struct{})
	require.True(t, budget.acquire(64, done))
	require.Equal(t, int64(8), budget.used.Load())
	acquired := make(chan bool, 1)
	go func() { acquired <- budget.acquire(1, done) }()
	select {
	case <-acquired:
		t.Fatal("producer exceeded byte budget")
	case <-time.After(20 * time.Millisecond):
	}
	budget.release(64)
	select {
	case result := <-acquired:
		require.True(t, result)
	case <-time.After(time.Second):
		t.Fatal("dequeue did not unblock producer")
	}
	require.True(t, budget.acquire(7, done))
	go func() { acquired <- budget.acquire(1, done) }()
	close(done)
	select {
	case result := <-acquired:
		require.False(t, result)
	case <-time.After(time.Second):
		t.Fatal("cancellation did not unblock producer")
	}
	budget.release(1)
	budget.release(7)
	require.Zero(t, budget.used.Load())
}

func TestBoundedSSESplitResetsPerEvent(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.SSEEventMaxBytes = 20
	cfg.Gateway.SSEEventMaxLines = 1
	scanner := bufio.NewScanner(strings.NewReader("data: one\r\n\r\ndata: two\n\ndata: tail"))
	scanner.Split(newBoundedSSESplit(cfg, 64, nil))
	var lines []string
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	require.NoError(t, scanner.Err())
	require.Equal(t, []string{"data: one", "", "data: two", "", "data: tail"}, lines)
}
