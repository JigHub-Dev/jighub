package celdas

import (
	"context"
	"strings"
	"testing"
)

// El texto de la comparación: cuentas, columnas, filas cambiadas y que un valor con saltos de línea no finja otra fila.
func TestTextoDeUnaComparacion(t *testing.T) {
	r := Compare(context.Background(), "t.csv", "t.csv", []byte("id,nombre\n1,pan\n"), []byte("id,nombre\n1,pan integral\n2,\"sal\n+ fila 9\"\n"))
	got := r.Text()
	for _, want := range []string{"Filas: 1 añadidas", "Columnas: id | nombre", "nombre=pan → pan integral", "sal⏎+ fila 9"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\n+ fila 9") {
		t.Errorf("el valor finge una fila:\n%s", got)
	}
	if got := Compare(context.Background(), "t.txt", "t.csv", nil, nil).Text(); !strings.Contains(got, "Antes era otro tipo de archivo (t.txt)") {
		t.Errorf("otro tipo: %q", got)
	}
}
