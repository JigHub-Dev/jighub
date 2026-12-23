package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/llevar"
	"jighub/internal/store"
)

// «Llevar al unirse» por las pantallas: quién lo pide, que al unirse entre por el trabajo de la cola (web.Server.RunBackports),
// una sola vez, y que sin permiso no entre nada. Usa el jigd de juguete de unir_cuando_pase_web_test.go.

func newBackportWeb(t *testing.T) *autoWeb {
	t.Helper()
	a := newAutoWeb(t)
	lastJigd.mu.Lock()
	a.trunks["v1"] = &troncoWeb{tip: 1, origin: 1, files: map[string]string{}}
	a.shows = true
	lastJigd.mu.Unlock()
	a.propose("pia")
	return a
}

func (a *autoWeb) backports() map[string]string {
	a.t.Helper()
	rows, err := a.q.ListProposalBackports(context.Background(), a.pr().ID)
	if err != nil {
		a.t.Fatal(err)
	}
	out := map[string]string{}
	for _, r := range rows {
		out[r.Trunk] = r.State
	}
	return out
}

func (a *autoWeb) runBackports() {
	a.t.Helper()
	if err := a.srv.RunBackports(context.Background(), jobs.BackportArgs{ProjectID: a.p.ID, Number: 1}, true); err != nil {
		a.t.Fatal(err)
	}
}

func (a *autoWeb) askBackport(handle, trunk string) int {
	a.t.Helper()
	a.as(handle)
	return a.postForm(a.t, autoWebBase+"/1/llevar-al-unir", url.Values{"destino": {trunk}}).Code
}

func (a *autoWeb) merge() {
	a.t.Helper()
	a.mustAsk("diego")
	a.green()
	a.run()
}

func TestLlevarAlUnirWebPedirYQuitar(t *testing.T) {
	a := newBackportWeb(t)
	if code := a.askBackport("lia", "v1"); code == http.StatusSeeOther && len(a.backports()) != 0 {
		t.Fatal("quien solo lee no puede pedirlo")
	}
	if code := a.askBackport("diego", "no-existe"); code != http.StatusNotFound || len(a.backports()) != 0 {
		t.Fatalf("tronco que no existe: %d, %v", code, a.backports())
	}
	if code := a.askBackport("diego", "v1"); code != http.StatusSeeOther || a.backports()["v1"] != llevar.BackportWaiting {
		t.Fatalf("pedir: %d, %v", code, a.backports())
	}
	a.as("diego")
	if b := a.get(t, autoWebBase+"/1").Body.String(); !strings.Contains(b, "se llevará al unirse") {
		t.Fatal("la propuesta no dice lo pedido")
	}
	a.runBackports() // sin unir no lleva nada
	if g := a.grafted(); len(g) != 0 {
		t.Fatalf("llevó antes de unir: %v", g)
	}
	if w := a.postForm(t, autoWebBase+"/1/no-llevar", url.Values{"destino": {"v1"}}); w.Code != http.StatusSeeOther || len(a.backports()) != 0 {
		t.Fatalf("quitar: %d, %v", w.Code, a.backports())
	}
}

func TestLlevarAlUnirWebLlevaUnaVezAlUnirse(t *testing.T) {
	a := newBackportWeb(t)
	if code := a.askBackport("diego", "v1"); code != http.StatusSeeOther {
		t.Fatalf("pedir: %d", code)
	}
	a.merge()
	a.runBackports()
	a.runBackports()
	g := a.grafted() // la unión y, una sola vez, el tronco de versión
	if len(g) != 2 || !strings.HasPrefix(g[1], "principal@") || a.backports()["v1"] != llevar.BackportDone {
		t.Fatalf("injertos %v, estado %v", g, a.backports())
	}
}

func TestLlevarAlUnirWebSinPermisoNoLleva(t *testing.T) {
	a := newBackportWeb(t)
	if code := a.askBackport("eva", "v1"); code != http.StatusSeeOther {
		t.Fatalf("pedir: %d", code)
	}
	ctx := context.Background()
	org, err := a.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: mustUser(t, a.env, "eva").ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	a.merge()
	a.runBackports()
	if g := a.grafted(); len(g) != 1 || a.backports()["v1"] != llevar.BackportFailed {
		t.Fatalf("sin permiso: injertos %v, estado %v", g, a.backports())
	}
}

// Con la puerta del destino cerrada no falla: espera con su motivo, se cuenta una sola vez y entra al abrirse.
func TestLlevarAlUnirWebCongeladoEsperaYEntra(t *testing.T) {
	a := newBackportWeb(t)
	if code := a.askBackport("diego", "v1"); code != http.StatusSeeOther {
		t.Fatalf("pedir: %d", code)
	}
	a.merge()
	frozen := true
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if op == "graft" && frozen && args["dry_run"] != true {
			details, _ := json.Marshal(map[string]any{"reason": "frozen", "trunk": "v1"})
			return nil, &jigd.Error{Op: "graft", Code: "Forbidden", Message: "congelado", Details: details}, true
		}
		return a.hook(op, args)
	}
	lastJigd.mu.Unlock()
	a.runBackports()
	a.backportDue()
	a.runBackports()
	if g := a.grafted(); len(g) != 1 || a.backports()["v1"] != llevar.BackportWaiting {
		t.Fatalf("congelado: injertos %v, estado %v", g, a.backports())
	}
	a.as("diego")
	body := a.get(t, autoWebBase+"/1").Body.String()
	if !strings.Contains(body, "en espera") || strings.Count(body, "todavía no la llevó a v1") != 1 {
		t.Fatal("tiene que decir que espera y contarlo una sola vez")
	}
	lastJigd.mu.Lock()
	frozen = false
	lastJigd.mu.Unlock()
	a.backportDue()
	a.runBackports()
	if g := a.grafted(); len(g) != 2 || a.backports()["v1"] != llevar.BackportDone {
		t.Fatalf("al abrirse: injertos %v, estado %v", g, a.backports())
	}
}

// backportDue hace que ya toque volver a probar.
func (a *autoWeb) backportDue() {
	a.t.Helper()
	if _, err := a.pool(a.t).Exec(context.Background(), `UPDATE proposal_backports SET retry_at = now() - interval '1 second' WHERE retry_at IS NOT NULL`); err != nil {
		a.t.Fatal(err)
	}
}

// Rechazada la aprobación de la zona, la petición falla con su motivo y se puede volver a pedir.
func TestLlevarAlUnirWebRechazadaFallaYSeRepite(t *testing.T) {
	a := newBackportWeb(t)
	if code := a.askBackport("diego", "v1"); code != http.StatusSeeOther {
		t.Fatalf("pedir: %d", code)
	}
	a.merge()
	state := "pending"
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		switch {
		case op == "graft" && args["dry_run"] != true && args["trunk"] == "v1":
			return map[string]any{"landed": false, "pending": true, "approval": "A1"}, nil, true
		case op == "approval":
			return map[string]any{"id": "A1", "state": state, "decision": map[string]any{"by": "eva", "reason": "falta una prueba"}}, nil, true
		case op == "approvals":
			return map[string]any{"approvals": []any{}}, nil, true
		}
		return a.hook(op, args)
	}
	lastJigd.mu.Unlock()
	a.runBackports()
	if a.backports()["v1"] != llevar.BackportHeld {
		t.Fatalf("retenida: %v", a.backports())
	}
	lastJigd.mu.Lock()
	state = "rejected"
	lastJigd.mu.Unlock()
	a.as("diego")
	if body := a.get(t, autoWebBase+"/1").Body.String(); !strings.Contains(body, "falta una prueba") || !strings.Contains(body, `name="destino" value="v1"`) {
		t.Fatal("tiene que decir el rechazo y dejar pedirlo otra vez")
	}
	a.runBackports()
	if a.backports()["v1"] != llevar.BackportFailed {
		t.Fatalf("rechazada: %v", a.backports())
	}
	if code := a.askBackport("diego", "v1"); code != http.StatusSeeOther || a.backports()["v1"] != llevar.BackportWaiting {
		t.Fatalf("repetir: %d, %v", code, a.backports())
	}
}

// No poder comprobar el permiso de quien lo pidió, o un jig ocupado hasta el último intento, no tira lo pedido.
func TestLlevarAlUnirWebUnFalloNoTiraLoPedido(t *testing.T) {
	a := newBackportWeb(t)
	if code := a.askBackport("diego", "v1"); code != http.StatusSeeOther {
		t.Fatalf("pedir: %d", code)
	}
	a.merge()
	rename := func(sql string) {
		t.Helper()
		if _, err := a.pool(t).Exec(context.Background(), sql); err != nil {
			t.Fatal(err)
		}
	}
	rename(`ALTER TABLE project_blocks RENAME TO project_blocks_fuera`)
	if err := a.srv.RunBackports(context.Background(), jobs.BackportArgs{ProjectID: a.p.ID, Number: 1}, true); err == nil {
		t.Fatal("el fallo tiene que salir para reintentarlo")
	}
	rename(`ALTER TABLE project_blocks_fuera RENAME TO project_blocks`)
	if a.backports()["v1"] != llevar.BackportWaiting {
		t.Fatalf("sin poder comprobar: %v", a.backports())
	}
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if op == "graft" && args["dry_run"] != true {
			return nil, &jigd.Error{Op: "graft", Code: "Busy", Message: "ocupado"}, true
		}
		return a.hook(op, args)
	}
	lastJigd.mu.Unlock()
	a.runBackports()
	if a.backports()["v1"] != llevar.BackportWaiting {
		t.Fatalf("jig ocupado: %v", a.backports())
	}
	lastJigd.mu.Lock()
	lastJigd.hook = a.hook
	lastJigd.mu.Unlock()
	a.backportDue()
	a.runBackports()
	if a.backports()["v1"] != llevar.BackportDone {
		t.Fatalf("al volver: %v", a.backports())
	}
}
