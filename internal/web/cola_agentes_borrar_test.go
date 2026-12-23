package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// Borrar lo que dejó un intento: solo quien tiene los ajustes del proyecto, confirmando, y queda en la auditoría.
func TestColaBorrarIntento(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	if w := e.post(t, base, url.Values{"titulo": {"Pieza"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	var id int64
	err := e.pl.QueryRow(context.Background(), `INSERT INTO issue_queue_attempts (project_id, issue_id, agent, outcome, tried, why, ended_at)
		SELECT i.project_id, i.id, 'bot', 'soltado', 'probé hunter2', 'sin permiso', now() FROM issues i JOIN projects p ON p.id = i.project_id
		WHERE p.slug = 'jig' AND i.number = 1 RETURNING id`).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	path := base + "/1/intentos/" + strconv.FormatInt(id, 10) + "/borrar"
	left := `SELECT count(*) FROM issue_queue_attempts WHERE tried <> ''`
	yes := url.Values{"confirmar": {"si"}}

	// Gestiona issues pero no los ajustes: ni se le ofrece ni puede. Fuera del proyecto, tampoco.
	carla, _ := e.conRol(t, "carla", "jig", "contributor")
	if b := body(carla.get(t, base+"/1")); strings.Contains(b, "Borrar el texto") {
		t.Fatal("se le ofrece a quien no puede")
	}
	eva, _ := e.account(t, "eva", "", "")
	for _, who := range []*env{carla, eva} {
		who.post(t, path, yes, nil)
		if e.cuenta(t, left) != 1 {
			t.Fatal("borró quien no podía")
		}
	}
	if w := e.post(t, path, url.Values{}, nil); w.Code != http.StatusSeeOther || e.cuenta(t, left) != 1 {
		t.Fatalf("sin confirmar: %d", w.Code)
	}
	if b := body(e.get(t, base+"/1")); !strings.Contains(b, "probé hunter2") || !strings.Contains(b, "Borrar el texto") {
		t.Fatal("la ficha no enseña el intento y cómo borrarlo")
	}
	if w := e.post(t, path, yes, nil); w.Code != http.StatusSeeOther || e.cuenta(t, left) != 0 {
		t.Fatalf("borrar: %d", w.Code)
	}
	if b := body(e.get(t, base+"/1")); strings.Contains(b, "hunter2") || !strings.Contains(b, "Una persona borró lo que dejó escrito") {
		t.Fatal("la ficha no dice que se borró")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'issue.queue.attempt_erased' AND org_id IS NOT NULL`); n != 1 {
		t.Fatalf("auditoría: %d", n)
	}
}
