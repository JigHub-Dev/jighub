package porrevisar

import "testing"

func TestSenalDePruebas(t *testing.T) {
	for it, want := range map[Item]string{
		{}:                            "",
		{TestsFailed: 1}:              "1 prueba falla",
		{TestsFailed: 3, Findings: 1}: "3 pruebas fallan; análisis: 1 resultado",
	} {
		if got := it.Signal(); got != want {
			t.Errorf("%q, se esperaba %q", got, want)
		}
	}
}
