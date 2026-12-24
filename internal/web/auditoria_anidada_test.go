package web

import (
	"strings"
	"testing"
)

func TestDetalleDeAuditoriaSinFormaInterna(t *testing.T) {
	got := auditDetail([]byte(`{"cambios":{"rol":"lector","activo":true},"lista":[{"nombre":"a"}],"nada":null}`))
	if strings.Contains(got, "map[") || strings.Contains(got, "<nil>") {
		t.Fatalf("detalle en crudo: %q", got)
	}
	want := "cambios: (activo: sí, rol: lector) · lista: (nombre: a) · nada: ninguno"
	if got != want {
		t.Fatalf("detalle = %q, esperado %q", got, want)
	}
}
