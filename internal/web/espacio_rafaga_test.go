package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// D63: una ráfaga a Ajustes → Espacio con jig sin contestar no deja sin base al resto del sitio, aunque haya una sola conexión.
func TestRafagaAEspacioNoCuelgaElSitio(t *testing.T) {
	e, _, check := oneConnEnv(t, fakeJigd(t, t.TempDir()))
	e.login(t)
	publicJig(t, e)
	e.srv.SetPlanWaitForTest(200 * time.Millisecond) // facturación enseña lo anotado sin aguardar los 5 s
	if _, err := e.pl.Exec(context.Background(), `INSERT INTO org_origins (organization_id, created_by, personal)
		SELECT o.id, u.id, false FROM organizations o, users u WHERE o.slug = 'equipo' AND u.handle = 'ana'
		ON CONFLICT (organization_id) DO UPDATE SET created_by = EXCLUDED.created_by`); err != nil {
		t.Fatal(err)
	}
	hold, entered := make(chan struct{}), make(chan struct{}, 1)
	lastJigd.mu.Lock()
	lastJigd.usageHold, lastJigd.usageEntered = hold, entered
	lastJigd.mu.Unlock()
	release := sync.OnceFunc(func() { close(hold) })
	defer release()

	const n = 20
	answers := make(chan *httptest.ResponseRecorder, n)
	for range n {
		go func() { answers <- e.get(t, "/ajustes/espacio") }()
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("la página no preguntó a jig")
	}
	other := make(chan *httptest.ResponseRecorder, 1)
	go func() { other <- e.get(t, "/orgs/equipo/facturacion") }()
	select {
	case w := <-other:
		check("facturación durante la ráfaga", w, http.StatusOK)
	case <-time.After(10 * time.Second):
		t.Fatal("con jig sin contestar, el resto del sitio no tiene conexión")
	}
	release()
	for range n {
		check("ajustes/espacio", <-answers, http.StatusOK)
	}
}
