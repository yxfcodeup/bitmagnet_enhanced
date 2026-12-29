package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/bitmagnet-io/bitmagnet/internal/gql"
	"github.com/bitmagnet-io/bitmagnet/internal/gql/resolvers"
	"github.com/bitmagnet-io/bitmagnet/internal/lazy"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

// stubSchema is the minimal executable schema these tests need: a schema the
// handler can parse against, plus a trivial execution result.
type stubSchema struct{ schema *ast.Schema }

func (s stubSchema) Schema() *ast.Schema { return s.schema }

func (s stubSchema) Complexity(string, string, int, map[string]any) (int, bool) {
	return 0, false
}

func (s stubSchema) Exec(ctx context.Context) graphql.ResponseHandler {
	return func(ctx context.Context) *graphql.Response {
		return &graphql.Response{Data: json.RawMessage(`{"name":"test"}`)}
	}
}

func newTestEngine(t *testing.T, cfg Config) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	schema := gqlparser.MustLoadSchema(&ast.Source{Input: `type Query { name: String! }`})
	b := builder{
		schema: lazy.New(func() (graphql.ExecutableSchema, error) {
			return stubSchema{schema: schema}, nil
		}),
		cfg: cfg,
	}
	e := gin.New()
	require.NoError(t, b.Apply(e))
	return e
}

func postGraphQL(t *testing.T, e *gin.Engine, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.ServeHTTP(w, req)
	return w
}

func TestPostBodyLimitReturns413(t *testing.T) {
	e := newTestEngine(t, Config{MaxBodyBytes: 64, MaxQueryComplexity: 10})
	body := `{"query":"{ name }","padding":"` + strings.Repeat("x", 200) + `"}`
	w := postGraphQL(t, e, body)
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
}

func TestComplexityLimitExceeded(t *testing.T) {
	e := newTestEngine(t, Config{MaxBodyBytes: 1 << 20, MaxQueryComplexity: 1})
	w := postGraphQL(t, e, `{"query":"{ a: name b: name }"}`)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "COMPLEXITY_LIMIT_EXCEEDED")
}

func TestIntrospectionGating(t *testing.T) {
	// The real generated schema resolves __schema without touching resolvers,
	// so the only variable under test is the Introspection extension.
	es := gql.NewExecutableSchema(gql.Config{Resolvers: &resolvers.Resolver{}})
	const introspection = `{"query":"{ __schema { queryType { name } } }"}`

	do := func(srv *handler.Server) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader(introspection))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w
	}

	disabled := do(newServer(es, NewDefaultConfig()))
	require.Contains(t, disabled.Body.String(), "errors", "introspection must be rejected by default")

	enabled := do(newServer(es, Config{AllowIntrospection: true, MaxQueryComplexity: 5000}))
	require.NotContains(t, enabled.Body.String(), "errors", "introspection works when explicitly enabled")
	require.Contains(t, enabled.Body.String(), "Query")
}

func TestPlaygroundGating(t *testing.T) {
	get := func(e *gin.Engine) int {
		req := httptest.NewRequest(http.MethodGet, "/graphql", nil)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, req)
		return w.Code
	}

	require.NotEqual(t, http.StatusOK, get(newTestEngine(t, NewDefaultConfig())), "playground must not be served by default")
	require.Equal(t, http.StatusOK, get(newTestEngine(t, Config{AllowPlayground: true, MaxQueryComplexity: 10})))
}
