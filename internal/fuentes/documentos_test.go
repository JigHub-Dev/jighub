package fuentes

import "testing"

func TestNombraRutaOSimboloEnteros(t *testing.T) {
	m, err := nameMatcher(names(Objetivo{Path: "web/a.go", Symbol: "Server.fill"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if n, line := lineWith(m, "# Guía\r\nrefill, web/a.gob, web/aXgo\nver `fill` \n"); n != 3 || line != "ver `fill`" {
		t.Fatalf("símbolo: %d %q", n, line)
	}
	if n, _ := lineWith(m, "está en web/a.go."); n != 1 {
		t.Fatalf("ruta: %d", n)
	}
}

// La función en la que caen unas líneas solo cuenta escrita como código: su nombre suelto puede ser una palabra cualquiera.
func TestNombreDeLaFuncionDeUnasLineas(t *testing.T) {
	m, err := nameMatcher([]string{"web/a.go"}, []string{"Total"})
	if err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]int{"Total a pagar": 0, "`Subtotal` y SubTotal()": 0, "ver `Total`": 1,
		"ver `precios.Total()`": 1, "llama a Total(lineas)": 1, "en web/a.go": 1} {
		if n, _ := lineWith(m, text); n != want {
			t.Errorf("%q: %d", text, n)
		}
	}
}

func TestQueEsUnDocumento(t *testing.T) {
	for file, want := range map[string]bool{"README.md": true, "docs/adr/1.md": true, "docs/notas.txt": true,
		"go.txt": false, "docs/x.go": false, "vendor/x/README.md": false} {
		if isDoc(file) != want {
			t.Errorf("%s: %v", file, !want)
		}
	}
	if got := docTitle("docs/a.md", "intro\n# Autoría por línea\n"); got != "Autoría por línea" {
		t.Errorf("título: %q", got)
	}
}
