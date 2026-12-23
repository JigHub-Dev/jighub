package terminal

import (
	"net/http"
	"strings"
	"testing"
)

func TestUnNoPorConfirmarDiceLaMarca(t *testing.T) {
	for campo, quiere := range map[string]string{
		`"source.confirm_private":true`: "Con jh: --publicar-privado.",
		`"confirm_uses":4`:              "Con jh: --usos 4.",
		`"allow_mass_delete":true`:      "Con jh: --borrado-masivo.",
		`"replace":["a.go","b/c.go"]`:   "Con jh: --reemplazar a.go,b/c.go.",
	} {
		f := errorAPI(&respuesta{estado: http.StatusConflict, cab: http.Header{},
			datos: []byte(`{"error":{"code":"x","message":"Falta confirmar.","details":{"set":{` + campo + `}}}}`)})
		if !strings.Contains(f.msg, quiere) {
			t.Errorf("%s: %q", campo, f.msg)
		}
	}
}
