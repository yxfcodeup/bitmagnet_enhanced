package httpserver

import (
	"errors"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNewHTTPServerAppliesTimeoutConfig(t *testing.T) {
	cfg := Config{
		LocalAddress:      ":0",
		ReadHeaderTimeout: 7 * time.Second,
		ReadTimeout:       8 * time.Second,
		WriteTimeout:      9 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    4096,
	}
	srv := newHTTPServer(cfg, http.NotFoundHandler())
	require.Equal(t, 7*time.Second, srv.ReadHeaderTimeout)
	require.Equal(t, 8*time.Second, srv.ReadTimeout)
	require.Equal(t, 9*time.Second, srv.WriteTimeout)
	require.Equal(t, 10*time.Second, srv.IdleTimeout)
	require.Equal(t, 4096, srv.MaxHeaderBytes)
}

// errListener fails Accept immediately so Serve returns a non-ErrServerClosed
// error without binding a real port or sleeping.
type errListener struct{ err error }

func (l errListener) Accept() (net.Conn, error) { return nil, l.err }
func (l errListener) Close() error              { return nil }
func (l errListener) Addr() net.Addr            { return nil }

func TestServeHTTPReportsServeErrorWithoutPanicking(t *testing.T) {
	serveErr := errors.New("accept failed")
	errCh := make(chan error, 1)
	require.NotPanics(t, func() {
		serveHTTP(&http.Server{}, errListener{err: serveErr}, func(err error) { errCh <- err })
	})
	require.ErrorIs(t, <-errCh, serveErr)
}

func TestServeHTTPIgnoresServerClosed(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv := &http.Server{Handler: http.NotFoundHandler()}

	var mu sync.Mutex
	called := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveHTTP(srv, ln, func(error) {
			mu.Lock()
			called = true
			mu.Unlock()
		})
	}()

	require.NoError(t, srv.Close())
	<-done

	mu.Lock()
	require.False(t, called, "ErrServerClosed must not be reported as a serve error")
	mu.Unlock()
}
