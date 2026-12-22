package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/approvals"
	"jighub/internal/store"
)

// Ataques a «Retirar esta versión» sobre el jigd de juguete: A3 es del agente «bea» y A4 de «ana», la dueña.
func decidedCalls() string {
	vivoCalls.mu.Lock()
	defer vivoCalls.mu.Unlock()
	return strings.Join(vivoCalls.list, "|")
}

func retirarEnv(t *testing.T) *env {
	t.Helper()
	vivoCalls.mu.Lock()
	vivoCalls.list = nil
	vivoCalls.mu.Unlock()
	e := newVivoEnv(t)
	e.login(t)
	cuentasDeAntes(t, e)
	return e
}

// cuentasDeAntes pone las cuentas como creadas antes de los cambios del jig de juguete, que tienen fecha fija: un nombre de
// carril solo se atribuye a una cuenta que ya existía (approvals.provenAccounts).
func cuentasDeAntes(t *testing.T, e *env) {
	t.Helper()
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE users SET created_at = '2020-01-01'`); err != nil {
		t.Fatal(err)
	}
}

func TestRetirarLoPropioNoApruebaNiTocaLoAjeno(t *testing.T) {
	e := retirarEnv(t)
	if w := post(t, e, "/equipo/jig/aprobaciones/A3/retirar", ""); w.Code != http.StatusForbidden {
		t.Errorf("retirar lo de un tercero: %d", w.Code)
	}
	if w := post(t, e, "/equipo/jig/aprobaciones/A4/aprobar", ""); w.Code != http.StatusForbidden {
		t.Errorf("aprobar lo propio: %d", w.Code)
	}
	// Nadie finge una retirada rechazando con su motivo.
	w := post(t, e, "/equipo/jig/aprobaciones/A3/rechazar", "motivo="+strings.ReplaceAll(approvals.WithdrawReason, " ", "+"))
	if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "r=motivo") {
		t.Errorf("rechazar con el motivo de la retirada: %d %q", w.Code, w.Header().Get("Location"))
	}
	if got := decidedCalls(); got != "" {
		t.Fatalf("no debía llegar nada a jigd: %q", got)
	}
	// El jigd de juguete sigue diciendo «pending» al releer: solo importa lo que se le pidió.
	post(t, e, "/equipo/jig/aprobaciones/A4/retirar", "")
	if got := decidedCalls(); got != "reject A4 by ana "+approvals.WithdrawReason {
		t.Fatalf("retirar lo propio es un reject a su nombre y nada más: %q", got)
	}
}

func TestLoDecididoNoOfreceRetirar(t *testing.T) {
	e := retirarEnv(t)
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO users (handle, display_name, kind, responsible_user_id, created_at) VALUES ('bea', 'Bea', 'agent', $1, '2020-01-01')`, mustUser(t, e, "ana").ID); err != nil {
		t.Fatal(err)
	}
	// A2 y A3 son del agente de ana: se retira la pendiente, no la que ya entró.
	b := body(e.get(t, "/equipo/jig/aprobaciones"))
	if !strings.Contains(b, "/aprobaciones/A3/retirar") || strings.Contains(b, "/aprobaciones/A2/retirar") {
		t.Error("solo lo pendiente ofrece retirar")
	}
}

// Desde la propuesta se retira sin que la ruta lleve el número de la aprobación.
func TestRetirarDesdeLaPropuesta(t *testing.T) {
	e := retirarEnv(t)
	if _, err := e.pool(t).Exec(context.Background(), `WITH nueva AS (
		INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name, org_id, pending_approval)
		SELECT p.id, 1, 'x', 1, 'user', $1, 'ana', p.org_id, 'A4' FROM projects p WHERE p.slug = 'jig' RETURNING id)
		INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT id, 1, 1, 'ana' FROM nueva`, mustUser(t, e, "ana").ID); err != nil {
		t.Fatal(err)
	}
	w := post(t, e, "/equipo/jig/propuestas/1/retirar", "")
	if got := decidedCalls(); w.Code != http.StatusSeeOther || got != "reject A4 by ana "+approvals.WithdrawReason {
		t.Fatalf("retirar desde la propuesta: %d %q", w.Code, got)
	}
}

// Quien propuso cierra lo suyo mientras espera (se retira antes); la de otra persona no se retira al cerrarla.
func TestCerrarLoPropioQueEsperaLoRetira(t *testing.T) {
	e := retirarEnv(t)
	other, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	proposal := func(n int, who store.User, approval string) {
		// Como la crea jighub: la propuesta nace con su primera versión.
		if _, err := e.pool(t).Exec(context.Background(), `WITH nueva AS (
			INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name, org_id, pending_approval)
			SELECT p.id, $1, 'x', 1, 'user', $2, $3, p.org_id, $4 FROM projects p WHERE p.slug = 'jig' RETURNING id)
			INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT id, 1, 1, $3 FROM nueva`, n, who.ID, who.Handle, approval); err != nil {
			t.Fatal(err)
		}
	}
	proposal(1, other, "A3")
	proposal(2, mustUser(t, e, "ana"), "A4")
	if w := post(t, e, "/equipo/jig/propuestas/1/cerrar", ""); w.Code != http.StatusUnprocessableEntity {
		t.Errorf("lo de otra persona que espera no se cierra, ni siendo dueña: %d", w.Code)
	}
	if got := decidedCalls(); got != "" {
		t.Fatalf("cerrar la de otra persona no retira nada: %q", got)
	}
	// El jigd de juguete sigue diciendo «pending», así que aquí solo cuenta lo que se le pidió.
	post(t, e, "/equipo/jig/propuestas/2/cerrar", "")
	if got := decidedCalls(); got != "reject A4 by ana "+approvals.WithdrawReason {
		t.Fatalf("cerrar la propia la retira: %q", got)
	}
}

func TestRetirarPideSesion(t *testing.T) {
	e := retirarEnv(t)
	for name, header := range map[string]string{"sin sesión": "", "con un token": "Bearer jhp_cualquiera"} {
		r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/equipo/jig/aprobaciones/A4/retirar", strings.NewReader(""))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://localhost:8080")
		if header != "" {
			r.Header.Set("Authorization", header)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		if w.Code == http.StatusOK || strings.Contains(w.Header().Get("Location"), "retirada") {
			t.Errorf("%s: %d %q", name, w.Code, w.Header().Get("Location"))
		}
	}
	if got := decidedCalls(); got != "" {
		t.Fatalf("sin sesión no se retira: %q", got)
	}
}

func TestRetirarLoDeTuAgente(t *testing.T) {
	e := retirarEnv(t)
	if _, err := e.pool(t).Exec(context.Background(), `INSERT INTO users (handle, display_name, kind, responsible_user_id, created_at) VALUES ('bea', 'Bea', 'agent', $1, '2020-01-01')`, mustUser(t, e, "ana").ID); err != nil {
		t.Fatal(err)
	}
	if b := body(e.get(t, "/equipo/jig/aprobaciones")); !strings.Contains(b, "/aprobaciones/A3/retirar") || strings.Contains(b, "/aprobaciones/A3/aprobar") {
		t.Error("lo de tu agente se retira y no se aprueba")
	}
	post(t, e, "/equipo/jig/aprobaciones/A3/retirar", "")
	if got := decidedCalls(); got != "reject A3 by ana "+approvals.WithdrawReason {
		t.Fatalf("retirar lo de tu agente: %q", got)
	}
}
