package postgres

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPoolConfigDefaults(t *testing.T) {
	cfg := NewDefaultConfig()
	require.Equal(t, int32(16), cfg.MaxConns)
	require.Equal(t, int32(2), cfg.MinConns)
	require.Equal(t, 30*time.Minute, cfg.MaxConnLifetime)
	require.Equal(t, 5*time.Minute, cfg.MaxConnIdleTime)
	require.Equal(t, time.Minute, cfg.HealthCheckPeriod)
}

func TestPoolConfigAppliesValues(t *testing.T) {
	cfg := NewDefaultConfig()
	cfg.DSN = "postgres://user:pass@localhost:5432/bitmagnet?sslmode=disable"
	cfg.MaxConns = 32
	cfg.MinConns = 4
	cfg.MaxConnLifetime = time.Hour
	cfg.MaxConnIdleTime = 10 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second

	pc, err := cfg.poolConfig()
	require.NoError(t, err)
	require.Equal(t, int32(32), pc.MaxConns)
	require.Equal(t, int32(4), pc.MinConns)
	require.Equal(t, time.Hour, pc.MaxConnLifetime)
	require.Equal(t, 10*time.Minute, pc.MaxConnIdleTime)
	require.Equal(t, 30*time.Second, pc.HealthCheckPeriod)
}

func TestPoolConfigRejectsInvalidValues(t *testing.T) {
	base := func() Config {
		cfg := NewDefaultConfig()
		cfg.DSN = "postgres://user:pass@localhost:5432/bitmagnet?sslmode=disable"
		return cfg
	}

	t.Run("min above max", func(t *testing.T) {
		cfg := base()
		cfg.MinConns = 20
		cfg.MaxConns = 10
		_, err := cfg.poolConfig()
		require.Error(t, err)
	})

	t.Run("zero max conns", func(t *testing.T) {
		cfg := base()
		cfg.MaxConns = 0
		_, err := cfg.poolConfig()
		require.Error(t, err)
	})

	t.Run("negative timeout", func(t *testing.T) {
		cfg := base()
		cfg.MaxConnIdleTime = -time.Second
		_, err := cfg.poolConfig()
		require.Error(t, err)
	})
}
