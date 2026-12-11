package service

import (
	"errors"
	"io"
	"time"
)

var errCompatStreamIdleTimeout = errors.New("upstream stream idle timeout")

type compatStreamIdleReader struct {
	body    io.ReadCloser
	timeout time.Duration
}

func (r *compatStreamIdleReader) Read(p []byte) (int, error) {
	timedOut := make(chan struct{})
	timer := time.AfterFunc(r.timeout, func() {
		_ = r.body.Close()
		close(timedOut)
	})
	n, err := r.body.Read(p)
	if !timer.Stop() {
		// Wait for Close to finish before another read or the caller's cleanup.
		<-timedOut
		return n, errCompatStreamIdleTimeout
	}
	return n, err
}

func (s *GatewayService) compatStreamReader(body io.ReadCloser) io.Reader {
	if s.cfg == nil || s.cfg.Gateway.StreamDataIntervalTimeout <= 0 {
		return body
	}
	return &compatStreamIdleReader{
		body:    body,
		timeout: time.Duration(s.cfg.Gateway.StreamDataIntervalTimeout) * time.Second,
	}
}
