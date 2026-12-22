package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

type vistosOut struct {
	CanMark bool              `json:"canMark"`
	Seen    map[string]string `json:"seen"`
}

func TestViewedFilesRoutes(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/cambio/2"
	get := func() vistosOut {
		t.Helper()
		w := e.get(t, base+"/vistos.json")
		var v vistosOut
		if w.Code != http.StatusOK || json.Unmarshal([]byte(body(w)), &v) != nil {
			t.Fatalf("vistos.json: %d %s", w.Code, body(w))
		}
		return v
	}
	mark := func(path string, seen bool) string {
		b, _ := json.Marshal(map[string]any{"path": path, "seen": seen})
		return string(b)
	}

	// El diff entrega el hash de cada archivo; es el mismo que guarda el servidor al marcar.
	var d struct{ Files []struct{ Path, Hash string } }
	if err := json.Unmarshal([]byte(body(e.get(t, base+"/diff.json"))), &d); err != nil || len(d.Files) != 1 || len(d.Files[0].Hash) != 32 {
		t.Fatalf("diff.json: %+v %v", d, err)
	}

	if v := get(); !v.CanMark || len(v.Seen) != 0 {
		t.Fatalf("al principio no hay nada visto: %+v", v)
	}
	// Antes de marcar, la pestaña no habla de vistos; la isla sí tiene dónde reescribirla.
	if b := body(e.get(t, base+"/archivos")); !strings.Contains(b, `<span class="tab-n">1</span>`) {
		t.Fatalf("pestaña sin vistos: %s", b[:min(len(b), 200)])
	}
	if !strings.Contains(body(e.get(t, base+"/archivos")), `data-vistos="1"`) {
		t.Fatal("la isla del cambio debe pedir los archivos vistos")
	}

	w := e.post(t, base+"/visto", nil, map[string]string{"json": mark("a.go", true)})
	if w.Code != http.StatusOK || !strings.Contains(body(w), d.Files[0].Hash) {
		t.Fatalf("marcar: %d %s", w.Code, body(w))
	}
	if v := get(); v.Seen["a.go"] != d.Files[0].Hash || len(v.Seen) != 1 {
		t.Fatalf("tras marcar: %+v", v)
	}
	// Marcar de nuevo es inofensivo; la pestaña ya dice «1 de 1 vistos»; otro @N no se mezcla.
	if w := e.post(t, base+"/visto", nil, map[string]string{"json": mark("a.go", true)}); w.Code != http.StatusOK {
		t.Fatalf("remarcar: %d", w.Code)
	}
	if b := body(e.get(t, base+"/archivos")); !strings.Contains(b, "1 de 1 vistos") {
		t.Fatal("la pestaña debe decir cuántos van vistos")
	}
	if b := body(e.get(t, "/equipo/jig/cambio/3/archivos")); strings.Contains(b, "de 1 vistos") {
		t.Fatal("@3 no hereda lo visto en @2")
	}

	// Un archivo que no está en el cambio, una ruta vacía y un cuerpo que no es JSON se rechazan.
	if w := e.post(t, base+"/visto", nil, map[string]string{"json": mark("nada.go", true)}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("archivo ajeno: %d", w.Code)
	}
	if w := e.post(t, base+"/visto", nil, map[string]string{"json": `{"seen":true}`}); w.Code != http.StatusBadRequest {
		t.Fatalf("sin ruta: %d", w.Code)
	}
	if w := e.post(t, "/equipo/jig/cambio/99/visto", nil, map[string]string{"json": mark("a.go", true)}); w.Code != http.StatusNotFound {
		t.Fatalf("@99: %d", w.Code)
	}
	// Es por persona: otra cuenta no ve lo de ana.
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	ana := e.cookie
	e.sessionFor(t, beto.ID)
	if v := get(); !v.CanMark || len(v.Seen) != 0 {
		t.Fatalf("beto: %+v", v)
	}
	e.cookie = ana

	// Desmarcar.
	if w := e.post(t, base+"/visto", nil, map[string]string{"json": mark("a.go", false)}); w.Code != http.StatusOK {
		t.Fatalf("desmarcar: %d", w.Code)
	}
	if v := get(); len(v.Seen) != 0 {
		t.Fatalf("tras desmarcar: %+v", v)
	}

	// Sin sesión no se escribe (este proyecto es privado: manda a entrar) y no queda nada.
	if w := e.post(t, base+"/visto", nil, map[string]string{"json": mark("a.go", true), "anon": "1"}); w.Code == http.StatusOK {
		t.Fatalf("sin sesión: %d", w.Code)
	}
	if v := get(); len(v.Seen) != 0 {
		t.Fatalf("la petición anónima escribió: %+v", v)
	}
}
