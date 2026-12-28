package postgres

import (
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	DSN               string
	Host              string
	User              string
	Port              uint
	Name              string
	ConnectionTimeout uint
	Password          string
	SSLMode           string
	SSLCertPath       string
	SSLKeyPath        string
	SSLRootCertPath   string
	// Connection pool sizing. instances * MaxConns must stay below the
	// PostgreSQL connection budget; the defaults are a starting point, tune
	// them from measured pool waits and database CPU, not by blindly raising.
	MaxConns          int32
	MinConns          int32
	MaxConnLifetime   time.Duration
	MaxConnIdleTime   time.Duration
	HealthCheckPeriod time.Duration
}

func NewDefaultConfig() Config {
	return Config{
		Host:              "localhost",
		User:              "postgres",
		Port:              5432,
		Name:              "bitmagnet",
		MaxConns:          16,
		MinConns:          2,
		MaxConnLifetime:   30 * time.Minute,
		MaxConnIdleTime:   5 * time.Minute,
		HealthCheckPeriod: time.Minute,
	}
}

// poolConfig parses the DSN and applies the pool sizing settings, rejecting
// configurations that would create an unusable pool.
func (c Config) poolConfig() (*pgxpool.Config, error) {
	if c.MaxConns <= 0 {
		return nil, fmt.Errorf("postgres.max_conns must be positive, got %d", c.MaxConns)
	}
	if c.MinConns < 0 {
		return nil, fmt.Errorf("postgres.min_conns must not be negative, got %d", c.MinConns)
	}
	if c.MinConns > c.MaxConns {
		return nil, fmt.Errorf("postgres.min_conns (%d) must not exceed postgres.max_conns (%d)", c.MinConns, c.MaxConns)
	}
	if c.MaxConnLifetime < 0 || c.MaxConnIdleTime < 0 || c.HealthCheckPeriod < 0 {
		return nil, fmt.Errorf("postgres connection pool durations must not be negative (lifetime=%s idle=%s healthCheck=%s)", c.MaxConnLifetime, c.MaxConnIdleTime, c.HealthCheckPeriod)
	}

	pc, err := pgxpool.ParseConfig(c.CreateDSN())
	if err != nil {
		return nil, err
	}

	pc.MaxConns = c.MaxConns
	pc.MinConns = c.MinConns
	pc.MaxConnLifetime = c.MaxConnLifetime
	pc.MaxConnIdleTime = c.MaxConnIdleTime
	pc.HealthCheckPeriod = c.HealthCheckPeriod

	return pc, nil
}

func (c *Config) CreateDSN() string {
	if c.DSN != "" {
		return c.DSN
	}

	vals := dbValues(c)
	p := make([]string, 0, len(vals))

	for k, v := range vals {
		p = append(p, fmt.Sprintf("%s=%s", k, v))
	}

	return strings.Join(p, " ")
}

func setIfNotEmpty(m map[string]string, key string, val interface{}) {
	strVal := fmt.Sprintf("%v", val)
	if strVal != "" {
		m[key] = strVal
	}
}

func setIfPositive(m map[string]string, key string, val uint) {
	if val > 0 {
		m[key] = fmt.Sprintf("%d", val)
	}
}

func dbValues(cfg *Config) map[string]string {
	p := map[string]string{}
	setIfNotEmpty(p, "dbname", cfg.Name)
	setIfNotEmpty(p, "user", cfg.User)
	setIfNotEmpty(p, "host", cfg.Host)
	setIfNotEmpty(p, "port", fmt.Sprintf("%d", cfg.Port))
	setIfNotEmpty(p, "sslmode", cfg.SSLMode)
	setIfPositive(p, "connect_timeout", cfg.ConnectionTimeout)
	setIfNotEmpty(p, "password", cfg.Password)
	setIfNotEmpty(p, "sslcert", cfg.SSLCertPath)
	setIfNotEmpty(p, "sslkey", cfg.SSLKeyPath)
	setIfNotEmpty(p, "sslrootcert", cfg.SSLRootCertPath)

	return p
}
