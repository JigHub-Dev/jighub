package web

import (
	"os"
	"strings"
	"testing"
)

// Sin aplazar lo que no se ve, la referencia de la API tarda el doble en pintarse.
func TestAPIRefDefersOffscreenSections(t *testing.T) {
	css, err := os.ReadFile("../../web/src/css/webhooks.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), ".apiref section { content-visibility: auto;") {
		t.Fatal("la referencia de la API ya no aplaza las secciones que no se ven")
	}
}
