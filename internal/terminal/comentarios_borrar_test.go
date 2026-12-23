package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBorrarUnComentarioPropio(t *testing.T) {
	var vistas []string
	negar := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vistas = append(vistas, r.Method+" "+r.URL.Path)
		if negar {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"forbidden","message":"Solo puedes borrar lo que escribiste tú."}}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	casos := []struct {
		args  []string
		envia string
	}{
		{[]string{"issue", "comentario", "borrar", "o/p", "3", "abc-1"}, "DELETE /api/v1/projects/o/p/issues/3/comments/abc-1"},
		{[]string{"propuesta", "comentario", "borrar", "o/p", "4", "abc-2"}, "DELETE /api/v1/projects/o/p/proposals/4/comments/abc-2"},
		{[]string{"cambio", "comentario", "borrar", "o/p", "@5", "abc-3"}, "DELETE /api/v1/projects/o/p/changes/5/comments/abc-3"},
		{[]string{"discusion", "comentario", "borrar", "o/p", "6", "abc-4"}, "DELETE /api/v1/projects/o/p/discussions/6/comments/abc-4"},
	}
	for _, c := range casos {
		vistas, negar = nil, false
		if code, _, errs := correr(dir, c.args...); code != salidaBien {
			t.Fatalf("%v: %d %s", c.args, code, errs)
		}
		if len(vistas) != 1 || vistas[0] != c.envia {
			t.Errorf("%v envió %q", c.args, vistas)
		}
		// El no del servidor (sin permiso, o el comentario de otro) no se da por hecho.
		negar = true
		if code, _, _ := correr(dir, c.args...); code == salidaBien {
			t.Errorf("%v: un 403 salió bien", c.args)
		}
	}
	vistas, negar = nil, false
	if code, _, _ := correr(dir, "issue", "comentario", "borrar", "o/p", "3", "../../x"); code != salidaUso || len(vistas) != 0 {
		t.Errorf("un id que cambia la ruta: %d %q", code, vistas)
	}
}

// Con --visto, el borrado va con If-Match y el 412 dice con qué orden volver a leer.
func TestBorrarUnComentarioSoloSiSigueIgual(t *testing.T) {
	var condicion string
	cambiado := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		condicion = r.Header.Get("If-Match")
		if cambiado {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPreconditionFailed)
			_, _ = w.Write([]byte(`{"error":{"code":"precondition_failed","message":"Cambió desde que lo leíste."}}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	orden := []string{"issue", "comentario", "borrar", "o/p", "3", "abc-1", "--visto", "m1"}
	if code, out, errs := correr(dir, orden...); code != salidaBien || condicion != `"m1"` || !strings.Contains(out, "Comentario borrado.") {
		t.Fatalf("%d %q %q %s", code, condicion, out, errs)
	}
	cambiado = true
	if code, _, errs := correr(dir, orden...); code == salidaBien || !strings.Contains(errs, "issue comentario ver") {
		t.Errorf("ya es otro: %d %s", code, errs)
	}
}
