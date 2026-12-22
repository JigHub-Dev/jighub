package api_test

import "testing"

// skip_formatting no abre nada: lo privado sigue sin existir para quien no puede leerlo.
func TestBlameSinFormatoRespetaLoPrivado(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.seedTrunk(t, f.priv, 1)
	url := "/api/v1/projects/acme/cerrado/blame?path=main.go&skip_formatting=true"
	if code, obj, _, _ := f.get(url, ""); code != 404 || errCode(obj) != "not_found" {
		t.Fatalf("anónimo en privado: %d %v", code, obj)
	}
}
