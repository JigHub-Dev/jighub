package rls

import (
	"context"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// setSQL copia el contexto a la sesión. `jighub.rls = 'on'` también: en modo cloud la RLS no depende de que alguien haya
// ejecutado ALTER ROLE.
const setSQL = `SELECT set_config('jighub.rls', 'on', false), set_config('jighub.org_id', $1, false),
	set_config('jighub.org_ids', $2, false), set_config('jighub.bypass', $3, false)`

// Guard es el gancho del pool: antes de entregar cada conexión copia el contexto de la consulta a la sesión.
type Guard struct {
	mu    sync.Mutex
	state map[*pgx.Conn]string // último contexto escrito en cada conexión: evita repetir el SET con la misma organización
}

// Installed dice si el pool fija la organización en sus conexiones (modo cloud). Sin ello la RLS está apagada y cualquier
// conexión ve lo mismo.
func Installed(cfg *pgxpool.Config) bool { return cfg.PrepareConn != nil }

// Install engancha el pool a las organizaciones. Solo en modo cloud; en single el pool queda como estaba y la RLS apagada.
//
// Se eligió «sesión por consulta, reescrita en cada adquisición» y no SET LOCAL ni RESET al devolver la conexión:
//   - SET LOCAL obligaría a abrir una transacción por consulta o a reescribirlas todas; esto no toca ninguna consulta.
//   - RESET al devolver depende de que nada falle entre medias (un pánico, un cierre abrupto); reescribir al adquirir no
//     depende de nada: la conexión sale con el contexto de quien la pide, venga de donde venga.
func Install(cfg *pgxpool.Config) *Guard {
	g := &Guard{state: map[*pgx.Conn]string{}}
	cfg.PrepareConn = g.prepare
	cfg.BeforeClose = g.forget
	return g
}

func (g *Guard) forget(c *pgx.Conn) {
	g.mu.Lock()
	delete(g.state, c)
	g.mu.Unlock()
}

func (g *Guard) prepare(ctx context.Context, c *pgx.Conn) (bool, error) {
	sc := From(ctx)
	key := sc.key()
	g.mu.Lock()
	cur, ok := g.state[c]
	g.mu.Unlock()
	if ok && cur == key {
		return true, nil
	}
	org, orgs, bypass := sc.settings()
	// Si el SET falla (también si ctx se canceló), la conexión se destruye y la consulta falla: se cierra, no se abre.
	if _, err := c.Exec(ctx, setSQL, org, orgs, bypass); err != nil {
		g.forget(c)
		return false, fmt.Errorf("rls: fijando la organización de la conexión: %w", err) // idioma: no: arranque, para quien opera
	}
	g.mu.Lock()
	g.state[c] = key
	g.mu.Unlock()
	return true, nil
}
