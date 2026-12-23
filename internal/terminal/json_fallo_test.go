package terminal

import (
	"encoding/json"
	"testing"
)

// Con --json, un fallo que no viene del servidor también es un JSON, y en la salida no queda nada.
func TestFalloLocalConJSON(t *testing.T) {
	for _, c := range []struct {
		args   []string
		salida int
		codigo string
	}{
		{[]string{"proyectos", "--json", "--no-existe"}, salidaUso, "usage"},
		{[]string{"no-hay-tal-orden", "--json"}, salidaUso, "usage"},
		{[]string{"proyectos", "--campos=name"}, salidaSesion, "no_session"},
	} {
		code, out, errs := correr(t.TempDir(), c.args...)
		var x struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if code != c.salida || out != "" || json.Unmarshal([]byte(errs), &x) != nil || x.Error.Code != c.codigo || x.Error.Message == "" {
			t.Errorf("%v: %d %q %q", c.args, code, out, errs)
		}
	}
}
