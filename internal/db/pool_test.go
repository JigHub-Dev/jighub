package db

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func parse(t *testing.T, url string) *pgxpool.Config {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestTunePoolDefaults(t *testing.T) {
	url := "postgres://u:p@127.0.0.1:5432/x?sslmode=disable"
	cfg := parse(t, url)
	tunePool(cfg, url, "")
	if cfg.MaxConns != DefaultMaxConns {
		t.Errorf("MaxConns=%d, esperaba %d", cfg.MaxConns, DefaultMaxConns)
	}
	if cfg.HealthCheckPeriod != 30*time.Second || cfg.MaxConnLifetime != 30*time.Minute || cfg.MaxConnIdleTime != 10*time.Minute {
		t.Errorf("tiempos del pool: %v %v %v", cfg.HealthCheckPeriod, cfg.MaxConnLifetime, cfg.MaxConnIdleTime)
	}
	if cfg.ConnConfig.ConnectTimeout != 10*time.Second {
		t.Errorf("ConnectTimeout=%v", cfg.ConnConfig.ConnectTimeout)
	}
}

func TestTunePoolEnvMaxConns(t *testing.T) {
	url := "postgres://u:p@127.0.0.1:5432/x"
	for _, c := range []struct {
		env  string
		want int32
	}{{"35", 35}, {" 8 ", 8}, {"0", DefaultMaxConns}, {"-3", DefaultMaxConns}, {"muchas", DefaultMaxConns}} {
		cfg := parse(t, url)
		tunePool(cfg, url, c.env)
		if cfg.MaxConns != c.want {
			t.Errorf("JIGHUB_DB_MAX_CONNS=%q: MaxConns=%d, esperaba %d", c.env, cfg.MaxConns, c.want)
		}
	}
}

func TestTunePoolURLWins(t *testing.T) {
	url := "postgres://u:p@127.0.0.1:5432/x?pool_max_conns=7&pool_health_check_period=5s&connect_timeout=2"
	cfg := parse(t, url)
	tunePool(cfg, url, "50")
	if cfg.MaxConns != 7 {
		t.Errorf("la URL debía mandar sobre la variable: MaxConns=%d", cfg.MaxConns)
	}
	if cfg.HealthCheckPeriod != 5*time.Second {
		t.Errorf("HealthCheckPeriod=%v", cfg.HealthCheckPeriod)
	}
	if cfg.ConnConfig.ConnectTimeout != 2*time.Second {
		t.Errorf("ConnectTimeout=%v", cfg.ConnConfig.ConnectTimeout)
	}
}
