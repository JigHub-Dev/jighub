package enclaro

import "testing"

func TestVerificacionEnEspanol(t *testing.T) {
	for codigo, quiere := range map[string]string{"reverted": "revertido", "green": "verificado", "pending": "sin verificar", "otro": "otro"} {
		if got := Verificacion(codigo); got != quiere {
			t.Errorf("%s: %q, quería %q", codigo, got, quiere)
		}
	}
}
