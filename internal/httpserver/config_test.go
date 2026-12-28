package httpserver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNewDefaultConfigHasServerTimeouts(t *testing.T) {
	cfg := NewDefaultConfig()
	require.Equal(t, 5*time.Second, cfg.ReadHeaderTimeout)
	require.Equal(t, 5*time.Minute, cfg.ReadTimeout)
	require.Equal(t, 5*time.Minute, cfg.WriteTimeout)
	require.Equal(t, 2*time.Minute, cfg.IdleTimeout)
	require.Equal(t, 1<<20, cfg.MaxHeaderBytes)
}