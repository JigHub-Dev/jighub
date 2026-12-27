package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

// La pantalla se pinta: la lista y el detalle para quien lee; los avisos, solo para quien puede entrar cambios.
func TestPantallaDeDependencias(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "deps", Name: "Deps", JigdProject: "deps", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO deps_state (project_id, tx, computed_at) VALUES ($1, 1, now())`,
		`INSERT INTO deps_file (project_id, path, ecosystem, tx, packages, knows_direct) VALUES ($1, 'go.mod', 'Go', 1, 2, true)`,
		`INSERT INTO deps_package (project_id, path, ecosystem, name, version, direct, dev, requires, since_tx)
			VALUES ($1, 'go.mod', 'Go', 'example.com/directa', '1.0.0', true, false, '{example.com/honda@2.0.0}', 1),
			       ($1, 'go.mod', 'Go', 'example.com/honda', '2.0.0', false, false, '{}', 1)`,
		`INSERT INTO deps_alert (project_id, ecosystem, name, version, vuln_id, severity, summary, fixed_in, first_tx)
			VALUES ($1, 'Go', 'example.com/honda', '2.0.0', 'GO-2026-0001', 'high', 'Desbordamiento de prueba', '2.0.1', 1)`,
	} {
		if _, err := e.pl.Exec(ctx, sql, p.ID); err != nil {
			t.Fatal(err)
		}
	}

	page := func(path string) string {
		t.Helper()
		w := e.get(t, path)
		out := body(w)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d\n%s", path, w.Code, out)
		}
		return out
	}
	const list = "/equipo/deps/dependencias"

	anon := page(list)
	if !strings.Contains(anon, "example.com/directa") || strings.Contains(anon, "GO-2026-0001") {
		t.Fatalf("anónimo: falta la lista o sobran los avisos\n%s", anon)
	}
	const detail = list + "?paquete=example.com%2Fhonda%402.0.0"
	if d := page(detail); !strings.Contains(d, "example.com/directa") || strings.Contains(d, "GO-2026-0001") {
		t.Fatalf("anónimo: el detalle no dice quién depende o enseña un aviso\n%s", d)
	}
	if sbom := page(list + "/sbom?formato=spdx"); !strings.Contains(sbom, "SPDX") || strings.Contains(sbom, "GO-2026-0001") {
		t.Fatalf("SBOM anónimo: %s", sbom)
	}

	e.login(t)
	own := page(list)
	for _, want := range []string{"GO-2026-0001", "2.0.1", "Descartar"} {
		if !strings.Contains(own, want) {
			t.Errorf("la dueña no ve %q", want)
		}
	}
	if !strings.Contains(own, detail+`#deps-detalle"`) {
		t.Error("el enlace de un paquete no baja hasta su detalle")
	}
	// En el teléfono las tablas se apilan y cada dato dice de qué columna es.
	for _, want := range []string{"tabla-apilable", `data-label="Subir a"`, `data-label="Versión"`, `data-label="Cambió en"`} {
		if !strings.Contains(own, want) {
			t.Errorf("falta %q para el teléfono", want)
		}
	}
	if !strings.Contains(page(detail), `id="deps-detalle"`) {
		t.Error("el detalle no tiene el ancla")
	}

	// Las fechas no quedan pegadas a la palabra o a la coma de antes.
	if _, err := e.pl.Exec(ctx, `INSERT INTO osv_sync (ecosystem, entries, bytes) VALUES ('Go', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pl.Exec(ctx, `UPDATE deps_alert SET dismissed_at = now(), dismiss_reason = 'no aplica',
		dismissed_by = (SELECT id FROM users ORDER BY created_at LIMIT 1) WHERE project_id = $1`, p.ID); err != nil {
		t.Fatal(err)
	}
	dated := page(list)
	// La base acaba de llegar y aún no se recalculó con ella: no se puede dar a entender que no hay fallos.
	if !strings.Contains(dated, "Go no está revisado con una base de fallos al día") || strings.Contains(dated, "Ningún fallo conocido sin atender") {
		t.Error("sin recalcular, la página da a entender que no hay fallos")
	}
	for _, want := range []string{"@1, <time", "base de <time"} {
		if !strings.Contains(dated, want) {
			t.Errorf("falta %q", want)
		}
	}
	if n := strings.Count(dated, ", <time"); n != 2 {
		t.Errorf("el calculado y el descartado llevan espacio tras la coma; hay %d", n)
	}

	// Sin paquetes no se habla de un filtro que nadie puso.
	for _, sql := range []string{`DELETE FROM deps_package WHERE project_id = $1`, `UPDATE deps_file SET packages = 0 WHERE project_id = $1`} {
		if _, err := e.pl.Exec(ctx, sql, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	if empty := page(list); !strings.Contains(empty, "No hay paquetes en los archivos") || strings.Contains(empty, "cumple el filtro") {
		t.Error("sin paquetes, la lista culpa a un filtro")
	}

	// Varios fallos del mismo paquete: se ofrece la versión que cubre todos y se dice si alguno no tiene arreglo.
	if _, err := e.pl.Exec(ctx, `INSERT INTO deps_alert (project_id, ecosystem, name, version, vuln_id, fixed_in, first_tx)
		VALUES ($1, 'Go', 'example.com/honda', '2.0.0', 'GO-2026-0002', '2.0.5', 1),
		       ($1, 'Go', 'example.com/honda', '2.0.0', 'GO-2026-0003', '2.0.9', 1),
		       ($1, 'Go', 'example.com/honda', '2.0.0', 'GO-2026-0004', '', 1)`, p.ID); err != nil {
		t.Fatal(err)
	}
	up := page(list)
	if strings.Count(up, ">2.0.9</span>") != 2 || strings.Contains(up, ">2.0.5</span>") || !strings.Contains(up, "No cierra todos") {
		t.Error("«Subir a» no da la mayor de las arregladas o calla el fallo sin arreglo")
	}

	// Archivado: lo último calculado y la fecha de la base con la que se comparó, sin prometer que se recalculará.
	for _, sql := range []string{`UPDATE projects SET archived_at = now() WHERE id = $1`,
		`UPDATE deps_file SET packages = 2 WHERE project_id = $1`, `UPDATE deps_state SET osv_sync = 'Go=1000000' WHERE project_id = $1`} {
		if _, err := e.pl.Exec(ctx, sql, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	old := page(list)
	if !strings.Contains(old, "Se comparó con la base de fallos de OSV descargada <time") || strings.Contains(old, "Vuelve a cargar") || strings.Contains(old, "no está revisado") {
		t.Error("archivado: no dice con qué base se comparó o promete lo que no hará")
	}
}
