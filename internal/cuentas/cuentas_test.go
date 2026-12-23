package cuentas_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/cuentas"
	"jighub/internal/dbtest"
)

func TestListarFiltra(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	if _, err := pool.Exec(ctx, `INSERT INTO users (handle, display_name, is_instance_admin) VALUES ('jefa', 'J', true), ('ana', 'A', false)`); err != nil {
		t.Fatal(err)
	}
	quienes := func(f cuentas.Filtro) []string {
		t.Helper()
		list, err := cuentas.Listar(ctx, pool, f, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range list {
			out = append(out, c.Usuario)
		}
		return out
	}
	if got := quienes(cuentas.Filtro{}); len(got) != 2 || got[0] != "ana" {
		t.Errorf("todas: %v", got)
	}
	if got := quienes(cuentas.Filtro{Administran: true}); len(got) != 1 || got[0] != "jefa" {
		t.Errorf("administran: %v", got)
	}
	// Quien nunca ha entrado cuenta como sin actividad.
	if got := quienes(cuentas.Filtro{SinActividad: 30}); len(got) != 2 {
		t.Errorf("sin actividad: %v", got)
	}
}
