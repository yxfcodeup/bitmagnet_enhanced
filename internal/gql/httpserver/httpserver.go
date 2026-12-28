package httpserver

import (
	"net/http"
	"time"

	"github.com/99designs/gqlgen/graphql"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/extension"
	"github.com/99designs/gqlgen/graphql/handler/lru"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/99designs/gqlgen/graphql/playground"
	"github.com/bitmagnet-io/bitmagnet/internal/httpserver"
	"github.com/bitmagnet-io/bitmagnet/internal/lazy"
	"github.com/gin-gonic/gin"
	"github.com/vektah/gqlparser/v2/ast"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

type Params struct {
	fx.In
	Schema lazy.Lazy[graphql.ExecutableSchema]
	Logger *zap.SugaredLogger
	Config Config
}

type Result struct {
	fx.Out
	Option httpserver.Option `group:"http_server_options"`
}

func New(p Params) Result {
	return Result{
		Option: &builder{
			schema: p.Schema,
			cfg:    p.Config,
		},
	}
}

type builder struct {
	schema lazy.Lazy[graphql.ExecutableSchema]
	cfg    Config
}

func (builder) Key() string {
	return "graphql"
}

func (b builder) Apply(e *gin.Engine) error {
	schema, err := b.schema.Get()
	if err != nil {
		return err
	}

	gql := newServer(schema, b.cfg)

	e.POST("/graphql", func(c *gin.Context) {
		// Bound the request body before gqlgen reads it. Content-Length covers
		// the common case deterministically; MaxBytesReader guards chunked
		// bodies whose declared size is unknown.
		if c.Request.Body != nil {
			if c.Request.ContentLength > b.cfg.MaxBodyBytes {
				c.AbortWithStatus(http.StatusRequestEntityTooLarge)
				return
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, b.cfg.MaxBodyBytes)
		}
		gql.ServeHTTP(c.Writer, c.Request)
	})

	if b.cfg.AllowPlayground {
		pg := playground.Handler("GraphQL playground", "/graphql")
		e.GET("/graphql", func(c *gin.Context) {
			pg.ServeHTTP(c.Writer, c.Request)
		})
	}

	return nil
}

func newServer(es graphql.ExecutableSchema, cfg Config) *handler.Server {
	srv := handler.New(es)

	srv.AddTransport(transport.Websocket{
		KeepAlivePingInterval: 10 * time.Second,
	})
	srv.AddTransport(transport.Options{})
	srv.AddTransport(transport.GET{})
	srv.AddTransport(transport.POST{})
	srv.AddTransport(transport.MultipartForm{})

	srv.SetQueryCache(lru.New[*ast.QueryDocument](1000))

	if cfg.AllowIntrospection {
		srv.Use(extension.Introspection{})
	}
	srv.Use(extension.FixedComplexityLimit(cfg.MaxQueryComplexity))
	srv.Use(extension.AutomaticPersistedQuery{
		Cache: lru.New[string](100),
	})

	return srv
}
