package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/deps"
)

// jh dependencias: un agente ve los avisos si puede entrar cambios y solo los descarta con project.settings de quien mantiene.
// Sin el permiso, y para un agente de otro dueño, es un no.
func TestJhDependencias(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.a.SetTools(api.Tools{Deps: &deps.Service{Q: f.q, Pool: f.pool, Authz: authz.New(f.q)}})
	for _, sql := range []string{
		`INSERT INTO deps_file (project_id, path, ecosystem, tx, packages, knows_direct) VALUES ($1, 'go.mod', 'Go', 1, 1, true)`,
		`INSERT INTO deps_package (project_id, path, ecosystem, name, version, direct, dev, since_tx) VALUES ($1, 'go.mod', 'Go', 'example.com/x', '1.0.0', true, false, 1)`,
	} {
		if _, err := f.pool.Exec(ctx, sql, f.priv.ID); err != nil {
			t.Fatal(err)
		}
	}
	var id string
	if err := f.pool.QueryRow(ctx, `INSERT INTO deps_alert (project_id, ecosystem, name, version, vuln_id, severity, first_tx)
		VALUES ($1, 'Go', 'example.com/x', '1.0.0', 'GO-2026-0001', 'high', 1) RETURNING id::text`, f.priv.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	f.botEnCerrado(t, "maintainer")
	base := f.servidor(t)
	jh := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings, authz.UserRead))

	for _, c := range []struct {
		orden []string
		tiene string
	}{
		{[]string{"dependencias", "acme/cerrado"}, "GO-2026-0001"},
		{[]string{"dependencia", "ver", "acme/cerrado", id}, "example.com/x 1.0.0"},
		{[]string{"dependencias", "paquetes", "acme/cerrado"}, "go.mod"},
		{[]string{"dependencias", "estado", "acme/cerrado"}, "go.mod"},
		{[]string{"dependencias", "sbom", "acme/cerrado"}, "spdxVersion"},
	} {
		if code, out := jh(c.orden...); code != 0 || !strings.Contains(out, c.tiene) {
			t.Fatalf("%v: %d %s", c.orden, code, out)
		}
	}

	sinPermiso := jhDe(t, base, f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	for _, orden := range [][]string{{"dependencias", "acme/cerrado"}, {"dependencia", "ver", "acme/cerrado", id},
		{"dependencia", "descartar", "acme/cerrado", id, "--motivo", "x"}} {
		if code, out := sinPermiso(orden...); code != 4 {
			t.Fatalf("sin permiso %v: %d %s", orden, code, out)
		}
	}
	ajeno := jhDe(t, base, f.otroAgente(t))
	for _, orden := range [][]string{{"dependencias", "acme/cerrado"}, {"dependencia", "ver", "acme/cerrado", id},
		{"dependencia", "descartar", "acme/cerrado", id, "--motivo", "x"}} {
		if code, out := ajeno(orden...); code != 5 {
			t.Fatalf("agente de otro dueño %v: %d %s", orden, code, out)
		}
	}

	if code, out := jh("dependencia", "descartar", "acme/cerrado", id, "--motivo", "No llamamos a esa función"); code != 0 {
		t.Fatalf("descartar: %d %s", code, out)
	}
	var quien string
	if err := f.pool.QueryRow(ctx, `SELECT dismissed_by::text FROM deps_alert WHERE id = $1`, id).Scan(&quien); err != nil || quien != f.bot.ID.String() {
		t.Fatalf("el descarte queda a nombre del agente: %q %v", quien, err)
	}
	if code, out := jh("dependencia", "reabrir", "acme/cerrado", id); code != 0 {
		t.Fatalf("reabrir: %d %s", code, out)
	}
}
