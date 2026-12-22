package main

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/dbtest"
)

func TestLeerCuentas(t *testing.T) {
	f, err := leerCuentas([]string{"--administran", "--sin-actividad", "90", "--sin-segundo-paso"})
	if err != nil || f != (filtroCuentas{administran: true, sinSegundoPaso: true, sinActividad: 90}) {
		t.Errorf("%+v %v", f, err)
	}
	for _, args := range [][]string{{"--sin-actividad"}, {"--sin-actividad", "0"}, {"--sin-actividad", "x"}, {"ana"}} {
		if _, err := leerCuentas(args); err == nil {
			t.Errorf("%q no falla", args)
		}
	}
}

func TestAdminCuentas(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO users (handle, display_name, is_instance_admin) VALUES ('jefa', 'J', true), ('ana', 'A', false)`); err != nil {
		t.Fatal(err)
	}
	lista := func(args ...string) string {
		var out strings.Builder
		if err := adminCuentas(ctx, pool, args, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if s := lista(); !strings.Contains(s, "jefa") || !strings.Contains(s, "ana") || !strings.Contains(s, "2 cuentas") {
		t.Errorf("todas:\n%s", s)
	}
	if s := lista("--administran"); !strings.Contains(s, "administra") || strings.Contains(s, "ana ") || !strings.Contains(s, "1 cuentas") {
		t.Errorf("administran:\n%s", s)
	}
}
