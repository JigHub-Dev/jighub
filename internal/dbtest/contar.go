package dbtest

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Consultas apunta lo que se pide a la base, para las pruebas que fijan cuánto se le pide.
type Consultas struct {
	mu   sync.Mutex
	sql  []string
	idas int
}

func (c *Consultas) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	c.mu.Lock()
	c.sql = append(c.sql, d.SQL)
	c.idas++
	c.mu.Unlock()
	return ctx
}

func (*Consultas) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// Un lote (db.Juntas) apunta cada consulta y es una sola ida.
func (c *Consultas) TraceBatchStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceBatchStartData) context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, q := range d.Batch.QueuedQueries {
		c.sql = append(c.sql, q.SQL)
	}
	c.idas++
	return ctx
}

func (*Consultas) TraceBatchQuery(context.Context, *pgx.Conn, pgx.TraceBatchQueryData) {}
func (*Consultas) TraceBatchEnd(context.Context, *pgx.Conn, pgx.TraceBatchEndData)     {}

// Idas es cuántas veces se fue a la base desde el último Tomar.
func (c *Consultas) Idas() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.idas
}

// Tomar devuelve lo pedido desde la vez anterior que contenga ese texto, y olvida todo.
func (c *Consultas) Tomar(texto string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, s := range c.sql {
		if strings.Contains(s, texto) {
			out = append(out, s)
		}
	}
	c.sql, c.idas = nil, 0
	return out
}

// Contado abre otro pool sobre la misma base que apunta sus consultas.
func Contado(t *testing.T, pool *pgxpool.Pool) (*pgxpool.Pool, *Consultas) {
	t.Helper()
	c := &Consultas{}
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = c
	p, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p, c
}
