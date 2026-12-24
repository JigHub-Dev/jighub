package web_test

import (
	"os"
	"strings"
	"testing"
)

func reglaCSS(t *testing.T, archivo, selector string) string {
	t.Helper()
	css, err := os.ReadFile("../../web/src/css/" + archivo)
	if err != nil {
		t.Fatal(err)
	}
	_, rule, ok := strings.Cut(string(css), selector+" {")
	if !ok {
		t.Fatalf("falta la regla %q en %s", selector, archivo)
	}
	rule, _, _ = strings.Cut(rule, "}")
	return rule
}

// En el teléfono, «Tope por tarea» reparte sus campos en renglones: ni casillas de 20 px ni el botón cortado.
func TestTopePorTareaParteEnElTelefono(t *testing.T) {
	if r := reglaCSS(t, "conversacion.css", ".etq-poner:has(> #tope-tokens)"); !strings.Contains(r, "flex-wrap: wrap") {
		t.Fatalf("el formulario del tope no parte: %q", r)
	}
	if r := reglaCSS(t, "conversacion.css", ".etq-poner > :is(#tope-tokens, #tope-minutos)"); !strings.Contains(r, "flex: 1 1 8rem") {
		t.Fatalf("las cifras del tope sin ancho: %q", r)
	}
}

// En el teléfono, los campos de «Poner en la cola» también reparten renglones.
func TestPonerEnLaColaParteEnElTelefono(t *testing.T) {
	if r := reglaCSS(t, "conversacion.css", ".etq-poner:has(> #cola-prioridad)"); !strings.Contains(r, "flex-wrap: wrap") {
		t.Fatalf("el formulario de la cola no parte: %q", r)
	}
	if r := reglaCSS(t, "conversacion.css", ".etq-poner > :is(#cola-prioridad, #cola-necesita, #cola-carpetas, #cola-talla, #cola-nivel)"); !strings.Contains(r, "flex: 1 1 8rem") {
		t.Fatalf("los campos de la cola sin ancho: %q", r)
	}
}

// En el teléfono, el ejemplo de «Nuevo plan» parte sus líneas y no desplaza la pantalla de lado.
func TestEjemploDelPlanParteEnElTelefono(t *testing.T) {
	r := reglaCSS(t, "issues.css", ".iss-nuevo > pre")
	if !strings.Contains(r, "white-space: pre-wrap") || !strings.Contains(r, "overflow-wrap: anywhere") {
		t.Fatalf("el ejemplo del plan no parte: %q", r)
	}
}
