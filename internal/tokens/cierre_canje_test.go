package tokens_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/cortejigd"
	"jighub/internal/rls"
	"jighub/internal/tokens"
)

// jigdCortado apunta a quién se le pide cortar.
type jigdCortado struct {
	mu   sync.Mutex
	subs []string
}

func (j *jigdCortado) Call(_ context.Context, _ string, args map[string]any, _ any) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if sub, _ := args["sub"].(string); sub != "jighub-sonda" {
		j.subs = append(j.subs, sub)
	}
	return nil
}

type canjeado struct {
	resp tokens.ExchangeResponse
	err  *tokens.OAuthError
}

type cruce struct {
	x      *xenv
	jigd   *jigdCortado
	cortes *cortejigd.Cortes
	raw    string
}

func newCruce(t *testing.T) *cruce {
	t.Helper()
	x := newXEnv(t)
	j := &jigdCortado{}
	cortes := &cortejigd.Cortes{DB: x.pool, JigD: j}
	x.ex.Emitidos = cortes
	c := &cruce{x: x, jigd: j, cortes: cortes, raw: x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead, authz.ProjectLand})}
	c.pasar(t) // lo que apuntó la preparación no cuenta
	j.subs = nil
	return c
}

func (c *cruce) pasar(t *testing.T) {
	t.Helper()
	if err := c.cortes.Pasar(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (c *cruce) canjear() <-chan canjeado {
	out := make(chan canjeado, 1)
	go func() {
		resp, oe := c.x.exchange(c.raw, nil)
		out <- canjeado{resp, oe}
	}()
	return out
}

func (c *cruce) tx(t *testing.T) pgx.Tx {
	t.Helper()
	tx, err := c.x.pool.Begin(rls.Maintenance(context.Background(), "prueba"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

const retirarCerrado = `UPDATE projects SET quarantined_at = now() WHERE jigd_project = 'cerrado'`

// El cierre tiene el proyecto y aún no confirmó: el canje, que calculó su alcance viéndolo abierto, lo espera sin quedarse
// con cerrojos y sale sin ese proyecto. No hace falta cortar nada.
func TestCierreAntesQueElCanje(t *testing.T) {
	c := newCruce(t)
	ctx := rls.Maintenance(context.Background(), "prueba")
	tx := c.tx(t)
	if tag, err := tx.Exec(ctx, retirarCerrado); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("retirar: %v (%d filas)", err, tag.RowsAffected())
	}
	canje := c.canjear()
	select {
	case r := <-canje:
		t.Fatalf("el canje no esperó al cierre: %+v %v", r.resp.Scope, r.err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	r := <-canje
	if r.err != nil {
		t.Fatal(r.err)
	}
	if strings.Contains(r.resp.Scope, "cerrado") || !strings.Contains(r.resp.Scope, "project:abierto:read") {
		t.Fatalf("alcance: %q", r.resp.Scope)
	}
	c.pasar(t)
	if slices.Contains(c.jigd.subs, "ana") {
		t.Fatalf("no había nada que cortar y se cortó: %v", c.jigd.subs)
	}
}

// El canje tiene el proyecto bloqueado y aún no confirmó su apunte: el cierre espera, y al entrar lo encuentra apuntado.
func TestCanjeAntesQueElCierre(t *testing.T) {
	c := newCruce(t)
	ctx := rls.Maintenance(context.Background(), "prueba")
	// Con la tabla de apuntes tomada, el canje se queda justo antes de apuntar, con sus proyectos ya bloqueados.
	freno := c.tx(t)
	if _, err := freno.Exec(ctx, `LOCK TABLE jigd_emitidos IN EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	canje := c.canjear()
	select {
	case r := <-canje:
		t.Fatalf("el canje entregó sin apuntar: %+v %v", r.resp.Scope, r.err)
	case <-time.After(300 * time.Millisecond):
	}
	cierre := make(chan error, 1)
	go func() {
		_, err := c.x.pool.Exec(ctx, retirarCerrado)
		cierre <- err
	}()
	select {
	case err := <-cierre:
		t.Fatalf("el cierre no esperó al canje: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := freno.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	r := <-canje
	if r.err != nil {
		t.Fatal(r.err)
	}
	if !strings.Contains(r.resp.Scope, "project:cerrado:read") {
		t.Fatalf("el canje iba antes y salió sin el proyecto: %q", r.resp.Scope)
	}
	if err := <-cierre; err != nil {
		t.Fatal(err)
	}
	c.pasar(t)
	if !slices.Contains(c.jigd.subs, "ana") {
		t.Fatalf("el token ya entregado no se cortó: %v", c.jigd.subs)
	}
}
