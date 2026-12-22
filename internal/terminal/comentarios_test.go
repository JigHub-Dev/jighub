package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEditarComentarioYClasificar(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		vistas = append(vistas, r.Method+" "+r.URL.Path+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"number":3,"milestone":"v2","type":"Fallo","status":"doing"}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	casos := []struct {
		args  []string
		envia string
	}{
		{[]string{"issue", "comentario", "editar", "o/p", "3", "abc-1", "--texto", "corregido"}, `PATCH /api/v1/projects/o/p/issues/3/comments/abc-1 {"body":"corregido"}`},
		{[]string{"propuesta", "comentario", "editar", "o/p", "4", "abc-2", "--texto", "otro"}, `PATCH /api/v1/projects/o/p/proposals/4/comments/abc-2 {"body":"otro"}`},
		{[]string{"cambio", "comentario", "editar", "o/p", "@5", "abc-3", "--texto", "más"}, `PATCH /api/v1/projects/o/p/changes/5/comments/abc-3 {"body":"más"}`},
		{[]string{"issue", "clasificar", "o/p", "3", "--hito", "v2", "--estado", "doing"}, `PATCH /api/v1/projects/o/p/issues/3 {"milestone":"v2","status":"doing"}`},
		{[]string{"issue", "clasificar", "o/p", "3", "--tipo", ""}, `PATCH /api/v1/projects/o/p/issues/3 {"type":""}`},
	}
	for _, c := range casos {
		vistas = nil
		if code, _, errs := correr(dir, c.args...); code != salidaBien {
			t.Fatalf("%v: %d %s", c.args, code, errs)
		}
		if len(vistas) != 1 || strings.TrimSpace(vistas[0]) != c.envia {
			t.Errorf("%v envió %q", c.args, vistas)
		}
	}

	// Lo mal escrito no llega al servidor: ni un id que cambie la ruta, ni un estado inventado, ni una orden sin qué cambiar.
	for _, args := range [][]string{
		{"issue", "comentario", "editar", "o/p", "3", "../../x", "--texto", "a"},
		{"issue", "comentario", "editar", "o/p", "3", "abc"},
		{"issue", "clasificar", "o/p", "3"},
		{"issue", "clasificar", "o/p", "3", "--estado", "hecho"},
	} {
		vistas = nil
		if code, _, _ := correr(dir, args...); code != salidaUso || len(vistas) != 0 {
			t.Errorf("%v: %d %q", args, code, vistas)
		}
	}
}
