package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Vistas de tablero por persona: se guardan, se abren por omisión, solo las ve su dueña, no cambian las del tablero y
// dejan de verse al perder el acceso.
func TestBoardMyViewsWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	const base = "/equipo/tableros/1"
	if w := e.post(t, "/equipo/tableros", url.Values{"titulo": {"Plan"}, "visibilidad": {"internal"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	e.post(t, base+"/items", url.Values{"borrador": {"Pensar la migración"}}, nil)
	shared := e.cuenta(t, `SELECT count(*) FROM board_views`)

	w := e.post(t, base+"/mis-vistas", url.Values{"nombre": {"Lo mío"}, "tipo": {"table"}, "q": {"migraci"}}, nil)
	m := regexp.MustCompile(`\?v=([0-9a-f-]{36})$`).FindStringSubmatch(w.Header().Get("Location"))
	if w.Code != http.StatusSeeOther || m == nil {
		t.Fatalf("guardar: %d %s", w.Code, w.Header().Get("Location"))
	}
	id := m[1]
	if b := body(e.get(t, base)); !strings.Contains(b, "Lo mío (mía)") || strings.Contains(b, `value="migraci"`) {
		t.Fatal("sin elegirla, el tablero sigue abriéndose en la primera del tablero")
	}
	if w := e.post(t, base+"/mi-vista-por-omision", url.Values{"vista": {id}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("por omisión: %d", w.Code)
	}
	if b := body(e.get(t, base)); !strings.Contains(b, `value="migraci"`) || !strings.Contains(b, "Dejar de abrir en esta vista") {
		t.Fatal("el tablero se abre en la mía")
	}
	if w := e.post(t, base+"/mis-vistas/"+id, url.Values{"q": {"pensar"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("cambiar: %d", w.Code)
	}
	e.post(t, base+"/mis-vistas/"+id+"/nombre", url.Values{"nombre": {"Abiertos"}}, nil)
	if b := body(e.get(t, base)); !strings.Contains(b, "Abiertos (mía)") || !strings.Contains(b, `value="pensar"`) {
		t.Fatal("cambio y nombre")
	}
	if n := e.cuenta(t, `SELECT count(*) FROM board_views`); n != shared {
		t.Fatalf("las del tablero no cambian: %d de %d", n, shared)
	}

	// La vista de otra persona no existe para quien pregunta: ni se ve ni se cambia.
	luis, err := e.q.CreateUser(t.Context(), store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE board_user_views SET user_id = $1`, luis.ID)
	e.exec(t, `DELETE FROM board_view_defaults`)
	if b := body(e.get(t, base+"?v="+id)); strings.Contains(b, "Abiertos (mía)") || strings.Contains(b, `value="pensar"`) {
		t.Fatal("la vista es de otra cuenta")
	}
	e.post(t, base+"/mis-vistas/"+id+"/borrar", nil, nil)
	e.post(t, base+"/mi-vista-por-omision", url.Values{"vista": {id}}, nil)
	if n := e.cuenta(t, `SELECT count(*) FROM board_user_views`); n != 1 {
		t.Fatalf("no se borra la de otra: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM board_view_defaults`); n != 0 {
		t.Fatalf("no se elige la de otra: %d", n)
	}

	// Sin sesión no se guarda nada.
	e.cookie = nil
	if w := e.post(t, base+"/mis-vistas", url.Values{"nombre": {"Anónima"}, "tipo": {"table"}}, nil); w.Code < 300 {
		t.Fatalf("anónimo: %d", w.Code)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM board_user_views`); n != 1 {
		t.Fatalf("vistas: %d", n)
	}
}
