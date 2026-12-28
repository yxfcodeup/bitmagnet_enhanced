package httpserver

import (
	"testing"
	"time"

	"github.com/gin-gonic/gin"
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

func TestDefaultSecurity(t *testing.T) {
	cfg := NewDefaultConfig()
	require.Equal(t, "127.0.0.1:3333", cfg.LocalAddress, "default listen address must be loopback-only")
	require.Equal(t, []string{"cors", "graphql", "health", "prometheus", "torznab", "webui"}, cfg.Options,
		"pprof and import must be opt-in")
	require.Empty(t, cfg.Cors.AllowedOrigins)
	require.Empty(t, cfg.Cors.AllowedHeaders)
	require.False(t, cfg.Cors.Debug)
}

type fakeOption struct{ key string }

func (f fakeOption) Key() string                 { return f.key }
func (fakeOption) Apply(*gin.Engine) error       { return nil }

func allFakeOptions() []Option {
	return []Option{
		fakeOption{"cors"}, fakeOption{"graphql"}, fakeOption{"health"},
		fakeOption{"prometheus"}, fakeOption{"torznab"}, fakeOption{"webui"},
		fakeOption{"pprof"}, fakeOption{"import"},
	}
}

func enabledKeys(t *testing.T, param []string) map[string]bool {
	t.Helper()
	options, err := resolveOptions(param, allFakeOptions())
	require.NoError(t, err)
	keys := make(map[string]bool, len(options))
	for _, o := range options {
		keys[o.Key()] = true
	}
	return keys
}

func TestResolveOptionsSecurity(t *testing.T) {
	defaults := enabledKeys(t, NewDefaultConfig().Options)
	require.False(t, defaults["pprof"], "pprof must not be enabled by default")
	require.False(t, defaults["import"], "import must not be enabled by default")
	for _, k := range []string{"cors", "graphql", "health", "prometheus", "torznab", "webui"} {
		require.True(t, defaults[k], "%s must be enabled by default", k)
	}

	all := enabledKeys(t, []string{"*"})
	require.True(t, all["pprof"], "an explicit * keeps the enable-everything semantics")
	require.True(t, all["import"])

	only := enabledKeys(t, []string{"pprof"})
	require.True(t, only["pprof"], "an explicit component key enables it")
	require.False(t, only["import"])
}