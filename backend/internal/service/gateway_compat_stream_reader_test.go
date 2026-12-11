//go:build unit

package service

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestCompatStreamIdleReaderClosesIdleBody(t *testing.T) {
	body, writer := io.Pipe()
	t.Cleanup(func() { _ = body.Close(); _ = writer.Close() })
	reader := &compatStreamIdleReader{body: body, timeout: 10 * time.Millisecond}
	_, err := reader.Read(make([]byte, 1))
	require.ErrorIs(t, err, errCompatStreamIdleTimeout)
	_, err = writer.Write([]byte("x"))
	require.ErrorIs(t, err, io.ErrClosedPipe)
}

func TestCompatStreamIdleReaderPreservesReadResults(t *testing.T) {
	upstreamErr := errors.New("upstream read failed")
	for _, tc := range []struct {
		name   string
		reader io.Reader
		want   string
		err    error
	}{
		{name: "data_and_eof", reader: iotest.DataErrReader(strings.NewReader("partial")), want: "partial"},
		{name: "read_error", reader: iotest.ErrReader(upstreamErr), err: upstreamErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := &compatStreamIdleReader{body: io.NopCloser(tc.reader), timeout: time.Minute}
			data, err := io.ReadAll(reader)
			require.ErrorIs(t, err, tc.err)
			require.Equal(t, tc.want, string(data))
		})
	}
}

func TestCompatStreamIdleReaderResetsTimeoutOnActiveReads(t *testing.T) {
	body, writer := io.Pipe()
	t.Cleanup(func() {
		_ = body.Close()
		_ = writer.Close()
	})
	written := make(chan error, 1)
	go func() {
		defer func() { _ = writer.Close() }()
		for range 4 {
			time.Sleep(100 * time.Millisecond)
			if _, err := writer.Write([]byte("x")); err != nil {
				written <- err
				return
			}
		}
		written <- nil
	}()

	reader := &compatStreamIdleReader{body: body, timeout: 250 * time.Millisecond}
	data, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, "xxxx", string(data))
	require.NoError(t, <-written)
}

func TestGatewayCompatStreamReaderTimeoutDisabled(t *testing.T) {
	body := io.NopCloser(strings.NewReader("data"))
	for _, cfg := range []*config.Config{
		nil,
		{},
		{Gateway: config.GatewayConfig{StreamDataIntervalTimeout: -1}},
	} {
		require.True(t, body == (&GatewayService{cfg: cfg}).compatStreamReader(body))
	}
}
