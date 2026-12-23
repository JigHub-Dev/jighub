package web

import (
	"jighub/internal/web/vistas/vbase"
	"testing"
)

// Lo que se copia desde una vista de código lleva el @N, y una ruta rara no rompe la orden ni el enlace.
func TestCopiasDeUnaVistaDeCodigo(t *testing.T) {
	l := vbase.CodeLinks{Base: "/acme/api", Tx: 7}
	got := copiasDe("https://hub.example.com/", "acme/api", l, "src/main.go", false)
	if got.Markdown != "[src/main.go @7](https://hub.example.com/acme/api/archivo/@7/src/main.go)" {
		t.Errorf("markdown: %q", got.Markdown)
	}
	if got.Ver != "jh archivo ver acme/api src/main.go --cambio @7" {
		t.Errorf("ver: %q", got.Ver)
	}
	if got.Bajar != "jh archivo bajar acme/api src/main.go --cambio @7" {
		t.Errorf("bajar: %q", got.Bajar)
	}
	if got := copiasDe("https://h", "acme/api", l, "a b/it's [1].go", false); got.Ver != `jh archivo ver acme/api 'a b/it'\''s [1].go' --cambio @7` {
		t.Errorf("comillas: %q", got.Ver)
	}
	if got := copiasDe("https://h", "acme/api", l, "", true); got.Ver != "jh archivos acme/api --cambio @7" {
		t.Errorf("raíz: %q", got.Ver)
	}
	for _, mala := range []string{"-rf", "a\nb", "a\u202eb"} {
		if got := copiasDe("https://h", "acme/api", l, mala, false); got.Ver != "" {
			t.Errorf("%q no se puede pegar en una terminal: %q", mala, got.Ver)
		}
	}
}
