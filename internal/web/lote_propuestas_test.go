package web_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestRevisionPorLotesEnUnaPropuesta(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	propuestaConCodigo(t, e)
	base := "/equipo/jig/propuestas/1/cambio/1"

	w := e.post(t, base+"/comentarios", nil, map[string]string{"json": `{"body":"secreto pendiente","path":"f.go","side":"new","line":3,"pending":true}`})
	if created := body(w); w.Code != http.StatusCreated || !strings.Contains(created, `"pending":true`) {
		t.Fatalf("pendiente: %d %s", w.Code, created)
	}
	if st := loteState(t, e, base); !st.Batch || len(st.Threads) != 1 || !st.Threads[0].Pending {
		t.Fatalf("lo que ve su autora: %+v", st)
	}
	if b := body(e.get(t, "/equipo/jig/propuestas/1")); !strings.Contains(b, "1 comentario pendiente") {
		t.Error("el resumen no avisa de lo que falta por enviar")
	}
	if b := body(e.get(t, "/equipo/jig/propuestas?q=is:comentada")); strings.Contains(b, "Una función") {
		t.Error("un pendiente no cuenta como comentario en la lista")
	}

	if w := e.post(t, base+"/revision/lote/enviar", nil, map[string]string{"json": `{"state":"comment","body":"en general bien"}`}); w.Code != http.StatusOK || !strings.Contains(body(w), `"sent":1`) {
		t.Fatalf("enviar: %d", w.Code)
	}
	if st := loteState(t, e, base); len(st.Threads) != 1 || st.Threads[0].Pending {
		t.Fatalf("tras enviar: %+v", st)
	}
	if b := body(e.get(t, "/equipo/jig/propuestas/1")); !strings.Contains(b, "envió una revisión con 1 comentario") {
		t.Error("falta el evento de la revisión")
	}
}
