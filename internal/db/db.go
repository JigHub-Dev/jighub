// Package db abre la conexión a PostgreSQL y aplica las migraciones de goose (embebidas) y las de River.
package db

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/rls"
)

// DefaultMaxConns es el tope de conexiones del pool si no se fija otro: PostgreSQL admite 100 por omisión y también se conectan
// las herramientas (psql, respaldos, otras réplicas), así que el pool no debe querer más de lo que le toca.
const DefaultMaxConns = 24

// ColaConns es el tope del pool de la cola (ForQueue), aparte de MaxConns.
const ColaConns = 4

// Connect abre el pool del modo single (sin aislamiento por organización) y comprueba que la base responde.
//
// El tope de conexiones sale de JIGHUB_DB_MAX_CONNS (por omisión DefaultMaxConns); si la URL ya trae `pool_max_conns`, manda la
// URL. El pool descarta solo las conexiones muertas (HealthCheckPeriod) y rota las viejas (MaxConnLifetime), así que se recupera
// de un reinicio de PostgreSQL sin que haga falta reiniciar jighub.
func Connect(ctx context.Context, url string, opts ...Option) (*pgxpool.Pool, error) {
	return connect(ctx, url, false, opts)
}

// Option cambia la configuración del pool.
type Option func(*pgxpool.Config)

// KeepWarm guarda siempre abiertas unas pocas conexiones, para que la primera visita tras un rato no pague abrirlas ni que
// PostgreSQL vuelva a leer el catálogo. Lo pide el servidor; una orden suelta, no. Si la URL trae `pool_min_conns`, manda la URL.
func KeepWarm() Option {
	return func(cfg *pgxpool.Config) {
		if cfg.MinConns == 0 {
			cfg.MinConns = min(warmConns, cfg.MaxConns)
		}
	}
}

// warmConns basta para lo que piden a la vez los trabajos fijos sin abrir otras, que nacerían frías.
const warmConns = 6

// ConnectCloud abre el pool del modo cloud: cada conexión sale con la organización del contexto de la consulta (package rls),
// así que toda consulta corre bajo la RLS. Sin organización en el contexto no ve nada.
func ConnectCloud(ctx context.Context, url string, opts ...Option) (*pgxpool.Pool, error) {
	return connect(ctx, url, true, opts)
}

func connect(ctx context.Context, url string, cloud bool, opts []Option) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("base de datos: %w", err) // idioma: no
	}
	tunePool(cfg, url, os.Getenv("JIGHUB_DB_MAX_CONNS"))
	for _, o := range opts {
		o(cfg)
	}
	sinJIT(cfg)
	UUIDDirecto(cfg)
	cfg.ShouldPing = hayQuePreguntar
	cfg.ConnConfig.Tracer = queryTracer{} // métricas de duración de consultas (trace.go)
	if cloud {
		rls.Install(cfg)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("base de datos: %w", err) // idioma: no
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("la base de datos no responde (¿está corriendo PostgreSQL y existe la base?): %w", err) // idioma: no
	}
	return pool, nil
}

// ForQueue abre un pool pequeño con la configuración de pool, para lo que River pregunta de su propia tabla. Sus colas preguntan todas
// en el mismo instante, una conexión cada una: en el pool de las páginas eso mantenía abiertas y en uso más de una docena, y
// PostgreSQL retiene en cada una el catálogo de las tablas que tocó y sus consultas preparadas (nace con 1,5 MB y llega a decenas).
func ForQueue(ctx context.Context, pool *pgxpool.Pool) (*pgxpool.Pool, error) {
	cfg := pool.Config() // una copia
	cfg.MaxConns, cfg.MinConns, cfg.MinIdleConns = min(ColaConns, cfg.MaxConns), 0, 0
	return pgxpool.NewWithConfig(ctx, cfg)
}

// VerifyCloud es la comprobación de arranque del modo cloud: el rol de la base obedece a la RLS, la política rige en las
// conexiones del pool y toda tabla está clasificada (rls.Scoped / rls.Global) y, si es de organización, protegida. Si falla,
// jighub no arranca: peor que no arrancar es servir a varias empresas sin aislamiento. Contra una base que una versión posterior
// ya migró, las tablas que esta no conoce se admiten si están protegidas, para poder volver a ella o reiniciarla.
func VerifyCloud(ctx context.Context, pool *pgxpool.Pool) error {
	if err := rls.VerifyRole(ctx, pool); err != nil {
		return err
	}
	if err := rls.VerifyActive(ctx, pool); err != nil {
		return err
	}
	p, err := MigracionesPendientes(ctx, pool)
	if err != nil {
		return fmt.Errorf("migraciones: %w", err)
	}
	return rls.VerifySchema(ctx, pool, len(p.Desconocidas) > 0)
}

// tunePool fija los valores del pool que no vienen en la URL. maxEnv es el texto de JIGHUB_DB_MAX_CONNS (vacío si no está).
func tunePool(cfg *pgxpool.Config, url, maxEnv string) {
	if !strings.Contains(url, "pool_max_conns") {
		cfg.MaxConns = DefaultMaxConns
		if v := strings.TrimSpace(maxEnv); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				cfg.MaxConns = int32(n)
			} else {
				slog.Warn("JIGHUB_DB_MAX_CONNS no es un entero positivo; se usa el valor por omisión", "valor", v, "omisión", DefaultMaxConns)
			}
		}
	}
	if cfg.MinConns > cfg.MaxConns {
		cfg.MinConns = cfg.MaxConns
	}
	if !strings.Contains(url, "pool_health_check_period") {
		cfg.HealthCheckPeriod = 30 * time.Second
	}
	if !strings.Contains(url, "pool_max_conn_lifetime") {
		cfg.MaxConnLifetime = 30 * time.Minute
	}
	if !strings.Contains(url, "pool_max_conn_lifetime_jitter") {
		cfg.MaxConnLifetimeJitter = 5 * time.Minute
	}
	if !strings.Contains(url, "pool_max_conn_idle_time") {
		cfg.MaxConnIdleTime = 90 * time.Second // una oleada de visitas abre muchas, y cada una retiene memoria en PostgreSQL (ForQueue)
	}
	if cfg.ConnConfig.ConnectTimeout == 0 {
		cfg.ConnConfig.ConnectTimeout = 10 * time.Second // sin esto, una base que no contesta deja colgado cada intento de conexión
	}
}

// sinJIT apaga el JIT de PostgreSQL en cada conexión de jighub: sus consultas duran milisegundos y compilar una que el
// planificador estima cara añade entre 100 y 200 ms. Se hace al conectar y no como parámetro de arranque, que un agrupador en
// modo sesión (PgBouncer) rechaza; el gancho va en ConnConfig, así que lo heredan las conexiones que se abren fuera del pool
// copiando su configuración (package candado). Si la URL ya dice algo de jit, manda la URL.
func sinJIT(cfg *pgxpool.Config) {
	params := cfg.ConnConfig.RuntimeParams
	if _, ok := params["jit"]; ok || strings.Contains(params["options"], "jit") {
		return
	}
	cfg.ConnConfig.AfterConnect = func(ctx context.Context, conn *pgconn.PgConn) error {
		return conn.Exec(ctx, "SET jit = off").Close()
	}
}
