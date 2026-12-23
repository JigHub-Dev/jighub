package mensaje

import "testing"

func TestTituloYCuerpo(t *testing.T) {
	const aval = "Co-Authored-By: Claude <noreply@ejemplo.test>"
	for _, c := range []struct{ entra, titulo, cuerpo string }{
		{"", "", ""},
		{"arregla el login", "arregla el login", ""},
		{"jig 300\n\n" + aval + "\n", "jig 300", aval},
		{"jig 300\r\n\r\nporque fallaba\r\ny se caía", "jig 300", "porque fallaba\ny se caía"},
		{"jig 300 " + aval, "jig 300", aval},
		{aval + "\n\narregla el login", "arregla el login", aval},
		{aval, SinTitulo, aval},
		{"quita la línea Co-Authored-By: del ejemplo", "quita la línea Co-Authored-By: del ejemplo", ""},
		{"escribe a eva@ejemplo.test si falla", "escribe a (correo oculto) si falla", ""},
	} {
		if got := Titulo(c.entra); got != c.titulo {
			t.Errorf("Titulo(%q) = %q", c.entra, got)
		}
		if got := Cuerpo(c.entra); got != c.cuerpo {
			t.Errorf("Cuerpo(%q) = %q", c.entra, got)
		}
		if got := Titulo(Titulo(c.entra)); got != c.titulo {
			t.Errorf("Titulo dos veces de %q = %q", c.entra, got)
		}
	}
}

func TestSinCorreos(t *testing.T) {
	for entra, sale := range map[string]string{
		"Signed-off-by: Eva Sol <eva@ejemplo.test>": "Signed-off-by: Eva Sol",
		"de eva.sol+x@mail.ejemplo.test.":           "de (correo oculto).",
		"clona git@github.com:org/repo.git":         "clona git@github.com:org/repo.git",
		"sube paquete@1.2.3 y actions/checkout@v4":  "sube paquete@1.2.3 y actions/checkout@v4",
		"compara @2..@6.diff":                       "compara @2..@6.diff",
		"avisa a @eva":                              "avisa a @eva",
	} {
		if got := SinCorreos(entra); got != sale {
			t.Errorf("SinCorreos(%q) = %q", entra, got)
		}
	}
}
