package web

import "testing"

func TestVueltaDeVisibilidad(t *testing.T) {
	for raw, want := range map[string]string{
		"/ana/recetas/ajustes":         "/ana/recetas/ajustes",
		"/nuevo?org=ana":               "/nuevo?org=ana",
		"https://otro.example/ajustes": "",
		"//otro.example/ana/x/ajustes": "",
		"/otra/recetas/ajustes":        "",
		"/ana/recetas":                 "",
		"/nuevo?org=otra":              "",
		"":                             "",
	} {
		if got := visBack(raw, "ana"); got != want {
			t.Errorf("visBack(%q) = %q, quería %q", raw, got, want)
		}
	}
}
