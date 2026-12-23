package webhooks_test

import (
	"testing"

	"jighub/internal/webhooks"
)

// Lo que causó una cuenta apartada no sale por webhook; soltada, vuelve a salir.
func TestDeUnaCuentaApartadaNoSaleNada(t *testing.T) {
	e := setup(t)
	r := newRecv(200)
	defer r.srv.Close()
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO users (handle, display_name, quarantined_at) VALUES ('apartada', 'apartada', now())`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.Create(e.ctx, webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}, nil, webhooks.Input{Name: "w", URL: r.srv.URL, Events: []string{webhooks.LandCreated}}); err != nil {
		t.Fatal(err)
	}
	emit := func() {
		e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Actor: "apartada"})
	}
	emit()
	// La causa otra persona, pero la nombra.
	e.s.Emit(e.ctx, webhooks.Event{Org: e.org, Project: e.p, Type: webhooks.LandCreated, Actor: "otra", Data: map[string]any{"para": "apartada"}})
	if r.count() != 0 {
		t.Fatalf("salió %d veces", r.count())
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET quarantined_at = NULL WHERE handle = 'apartada'`); err != nil {
		t.Fatal(err)
	}
	emit()
	if r.count() != 1 {
		t.Fatalf("soltada, salió %d veces", r.count())
	}
}
