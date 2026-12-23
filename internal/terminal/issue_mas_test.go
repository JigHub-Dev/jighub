package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Fijar, sub-issues, dependencias y duplicado mandan el PATCH justo; un 403 del servidor sale como sin permiso. Bloquear una
// conversación es moderar: no hay orden.
func TestIssueFijarYRelaciones(t *testing.T) {
	var visto string
	codigo := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		visto = r.Method + " " + r.URL.Path + " " + strings.TrimSpace(string(b))
		w.WriteHeader(codigo)
		if codigo != http.StatusOK {
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"no"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"number":3,"state":"open","parent":2,"blocked_by":[{"number":4,"state":"open","title":"x"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	const ruta = "PATCH /api/v1/projects/o/p/issues/3 "
	for _, c := range []struct {
		args []string
		pide string
	}{
		{[]string{"issue", "fijar", "o/p", "3"}, `{"pinned":true}`},
		{[]string{"issue", "desfijar", "o/p", "3"}, `{"pinned":false}`},
		{[]string{"issue", "padre", "o/p", "3", "#2"}, `{"parent":2}`},
		{[]string{"issue", "padre", "o/p", "3", "ninguno"}, `{"parent":0}`},
		{[]string{"issue", "ordenar", "o/p", "3", "#4,2"}, `{"sub_issues_order":[4,2]}`},
		{[]string{"issue", "depende", "o/p", "3", "--poner", "4,#5", "--quitar", "6"}, `{"add_blocked_by":[4,5],"remove_blocked_by":[6]}`},
		{[]string{"issue", "cerrar", "o/p", "3", "--duplicado-de", "1"}, `{"duplicate_of":1,"state":"closed","state_reason":"duplicate"}`},
	} {
		if code, _, errs := correr(dir, c.args...); code != salidaBien || visto != ruta+c.pide {
			t.Errorf("%v: %d %q %s", c.args, code, visto, errs)
		}
	}
	visto = ""
	for _, mal := range [][]string{
		{"issue", "padre", "o/p", "3", "x"},
		{"issue", "bloquear", "o/p", "3"},
		{"issue", "desbloquear", "o/p", "3"},
		{"issue", "cerrar", "o/p", "3", "--duplicado-de", "1", "--motivo", "resolved"},
	} {
		if code, _, _ := correr(dir, mal...); code != salidaUso || visto != "" {
			t.Errorf("%v: %d %q", mal, code, visto)
		}
	}
	codigo = http.StatusForbidden
	if code, _, _ := correr(dir, "issue", "fijar", "o/p", "3"); code != salidaPermiso {
		t.Errorf("sin permiso: %d", code)
	}
}
