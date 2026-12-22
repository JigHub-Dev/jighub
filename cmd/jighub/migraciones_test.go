package main

import (
	"errors"
	"strings"
	"testing"

	"jighub/internal/db"
	"jighub/internal/migcheck"
)

func TestInformarMigraciones(t *testing.T) {
	rompe := migcheck.Hallazgo{Archivo: "2_x.sql", Linea: 3, Detalle: "borra la tabla cosas", Rompe: true}
	for _, c := range []struct {
		nombre string
		p      db.Pendientes
		corte  bool
		dice   string
	}{
		{"al día", db.Pendientes{}, false, "No hay migraciones pendientes"},
		{"instalación nueva", db.Pendientes{BaseVacia: true, Goose: []string{"1.sql"}}, false, "base está vacía"},
		{"compatible", db.Pendientes{Goose: []string{"2_x.sql"}}, false, "sin corte"},
		{"con corte", db.Pendientes{Goose: []string{"2_x.sql"}, Hallazgos: []migcheck.Hallazgo{rompe}}, true, "CORTE 2_x.sql:3: borra la tabla cosas"},
	} {
		var b strings.Builder
		err := informarMigraciones(&b, c.p)
		if got := errors.Is(err, salidaRequiereCorte); got != c.corte || err != nil && !got {
			t.Errorf("%s: error %v", c.nombre, err)
		}
		if !strings.Contains(b.String(), c.dice) {
			t.Errorf("%s: falta %q en:\n%s", c.nombre, c.dice, b.String())
		}
	}
}
