package jigd

import (
	"encoding/json"
	"testing"
)

// La respuesta de `show` tal como la da jig: solo el informe que nombra ese @N y esa hora dice que revirtió el verificador.
func TestByVerifierSoloConElInformeDeEseRegistro(t *testing.T) {
	const head = `{"tx":6,"time_unix_ms":500,"agent":"jigd","kind":{"type":"revert","of":2},"links":{"in":[],"out":[]}`
	for caso, c := range map[string]struct {
		body string
		want bool
	}{
		"la del verificador":                         {head + `,"report":{"of":2,"revert":6,"time_ms":500}}`, true},
		"firmada como jigd y sin informe":            {head + `}`, false},
		"a mano después: el informe es de otra":      {head + `,"report":{"of":2,"revert":4,"time_ms":100}}`, false},
		"a mano en el @N que el verificador preveía": {head + `,"report":{"of":2,"revert":6,"time_ms":499}}`, false},
		"un land con el informe de su propio revert": {`{"tx":6,"time_unix_ms":500,"kind":{"type":"land"},"report":{"revert":6,"time_ms":500}}`, false},
	} {
		var s Show
		if err := json.Unmarshal([]byte(c.body), &s); err != nil {
			t.Fatalf("%s: %v", caso, err)
		}
		if got := s.ByVerifier(); got != c.want {
			t.Errorf("%s: %v", caso, got)
		}
	}
}
