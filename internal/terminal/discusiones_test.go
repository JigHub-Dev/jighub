package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Cada orden de discusiones llama a su ruta, y un no del servidor (un agente sin permiso, lo de otro) sale como fallo.
func TestOrdenesDeDiscusiones(t *testing.T) {
	var vista string
	negar := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		vista = strings.TrimSpace(r.Method + " " + r.URL.RequestURI() + " " + string(body))
		w.Header().Set("Content-Type", "application/json")
		if negar {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"Solo quien la abrió o quien modera."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"number":3,"data":[]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	base := "/api/v1/projects/o/p"
	for _, c := range []struct {
		args []string
		pide string
	}{
		{[]string{"discusiones", "o/p", "--categoria", "ideas"}, "GET " + base + "/discussions?category=ideas"},
		{[]string{"discusiones", "o/p", "--sin-responder"}, "GET " + base + "/discussions?answered=false&state=abierta"},
		{[]string{"discusiones", "o/p", "--respondidas"}, "GET " + base + "/discussions?answered=true"},
		{[]string{"discusion", "ver", "o/p", "3"}, "GET " + base + "/discussions/3"},
		{[]string{"discusiones", "o/p", "--autor", "yo"}, "GET " + base + "/discussions?author=yo"},
		{[]string{"discusion", "buscar", "--sin-responder", "--buscar", "hola"}, "GET /api/v1/search/discussions?answered=false&q=hola&state=abierta"},
		{[]string{"discusion", "buscar", "--organizacion", "acme", "--tipo", "anuncio"}, "GET /api/v1/search/discussions?kind=anuncio&org=acme"},
		{[]string{"discusion", "responder", "o/p", "3", "--texto", "hola"}, "POST " + base + `/discussions/3/comments {"body":"hola"}`},
		{[]string{"discusion", "editar", "o/p", "3", "--visto", "m", "--titulo", "Otro"}, "PATCH " + base + `/discussions/3 {"text_version":"m","title":"Otro"}`},
		{[]string{"discusion", "cerrar", "o/p", "3", "--duplicada-de", "1"}, "PATCH " + base + `/discussions/3 {"duplicate_of":1,"state":"cerrada","state_reason":"duplicate"}`},
		{[]string{"discusion", "reabrir", "o/p", "3"}, "PATCH " + base + `/discussions/3 {"state":"abierta"}`},
		{[]string{"discusion", "respuesta", "o/p", "3", "ab-1"}, "PATCH " + base + `/discussions/3 {"answer_comment_id":"ab-1"}`},
		{[]string{"discusion", "categoria", "o/p", "3", "ideas"}, "PATCH " + base + `/discussions/3 {"category":"ideas"}`},
		{[]string{"discusion", "convertir", "o/p", "3"}, "POST " + base + "/discussions/3/convert {}"},
		{[]string{"issue", "convertir", "o/p", "4", "--categoria", "ideas"}, "POST " + base + `/issues/4/convert {"category":"ideas"}`},
	} {
		negar = false
		if code, _, errs := correr(dir, c.args...); code != salidaBien || vista != c.pide {
			t.Errorf("%v: %d %q %s", c.args, code, vista, errs)
		}
		negar = true
		if code, _, _ := correr(dir, c.args...); code == salidaBien {
			t.Errorf("%v: un no del servidor no es un éxito", c.args)
		}
	}
}
