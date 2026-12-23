package main

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

func TestAdminCuotas(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	if _, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	cloud := config.Config{Mode: config.ModeCloud}
	run := func(cfg config.Config, args ...string) (string, error) {
		var out strings.Builder
		err := adminCuotas(ctx, cfg, pool, args, &out)
		return out.String(), err
	}
	if out, err := run(cloud); err != nil || !strings.Contains(out, "Ninguna organización") {
		t.Fatalf("sin excepciones: %q %v", out, err)
	}
	out, err := run(cloud, "acme", "fijar", "projects", "12", "--nota", "piloto")
	if err != nil || !strings.Contains(out, "piloto") {
		t.Fatalf("fijar: %q %v", out, err)
	}
	if out, err = run(cloud); err != nil || !strings.Contains(out, "acme") || !strings.Contains(out, "12") {
		t.Fatalf("lista: %q %v", out, err)
	}
	if out, err = run(cloud, "acme", "plan", "equipo"); err != nil || !strings.Contains(out, "plan equipo") {
		t.Fatalf("plan: %q %v", out, err)
	}
	if _, err = run(cloud, "acme", "quitar", "projects"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{
		{"nadie"},
		{"acme", "quitar", "projects"},
		{"acme", "fijar", "projects", "muchos"},
		{"acme", "fijar", "nada", "1"},
		{"acme", "plan", "nada"},
		{"acme", "borrar"},
	} {
		if _, err := run(cloud, bad...); err == nil {
			t.Errorf("%v: se admitió", bad)
		}
	}
	if _, err := run(config.Config{Mode: config.ModeSingle}, "acme", "fijar", "projects", "1"); err == nil {
		t.Error("en una instalación de una empresa no se fija nada")
	}
}
