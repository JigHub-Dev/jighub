package web

import "testing"

func TestVueltaDeVisibilidad(t *testing.T) {
	for raw, want := range map[string]string{
		"/ana/recetas/ajustes/acceso":         "/ana/recetas/ajustes/acceso",
		"/nuevo?org=ana":                      "/nuevo?org=ana",
		"https://otro.example/ajustes/acceso": "",
		"//otro.example/ana/x/ajustes/acceso": "",
		"/otra/recetas/ajustes/acceso":        "",
		"/ana/recetas":                        "",
		"/nuevo?org=otra":                     "",
		"":                                    "",
	} {
		if got := visBack(raw, "ana"); got != want {
			t.Errorf("visBack(%q) = %q, quería %q", raw, got, want)
		}
	}
}
