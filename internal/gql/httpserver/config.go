package httpserver

// Config bounds the resources a single GraphQL request may consume and gates
// the debug surfaces. Defaults are conservative for a public deployment;
// operators who need the playground, introspection, or larger queries can
// raise them through the gql_http config keys.
type Config struct {
	// MaxBodyBytes caps the request body of POST/MultipartForm transports.
	// GET queries are bounded by the URL and header limits instead; WebSocket
	// frames keep their transport-level message limit.
	MaxBodyBytes int64
	// MaxQueryComplexity caps the calculated complexity of any operation,
	// across all transports.
	MaxQueryComplexity int
	// AllowPlayground serves the GraphQL playground on GET /graphql.
	AllowPlayground bool
	// AllowIntrospection enables the __schema/__type introspection fields.
	AllowIntrospection bool
}

func NewDefaultConfig() Config {
	return Config{
		MaxBodyBytes:       1 << 20,
		MaxQueryComplexity: 5000,
		AllowPlayground:    false,
		AllowIntrospection: false,
	}
}
