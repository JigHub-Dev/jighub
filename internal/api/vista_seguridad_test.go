package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/analysis"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/community"
	"jighub/internal/deps"
	"jighub/internal/store"
)

// sembrarSeguridad deja en p un aviso de dependencias, dos claves abiertas (una retenida) y un SARIF con un hallazgo de
// seguridad abierto, otro descartado y uno que no es de seguridad.
func sembrarSeguridad(t *testing.T, f *fixture, p store.Project, severity string) {
	t.Helper()
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO deps_alert (project_id, ecosystem, name, version, vuln_id, severity, first_tx)
		VALUES ($1, 'Go', 'example.com/x', '1.0.0', 'GO-2026-0001', $2, 1)`, p.ID, severity)
	exec(`INSERT INTO leaked_secrets (project_id, org_id, fingerprint, rule, path, line, tx)
		VALUES ($1, $2, '\x01', 'aws', 'a.env', 1, 3), ($1, $2, '\x02', 'aws', 'b.env', 1, 0)`, p.ID, p.OrgID)
	exec(`WITH r AS (INSERT INTO analysis_report (project_id, tx, kind, tool) VALUES ($1, 2, 'sarif', 'sem') RETURNING id)
		INSERT INTO analysis_finding (report_id, project_id, rank, fingerprint, level, severity, security, message)
		SELECT r.id, $1, 1, x.fp, 'error', 'high', x.sec, 'm' FROM r, (VALUES ('a', true), ('b', true), ('c', false)) AS x(fp, sec)`, p.ID)
	exec(`INSERT INTO analysis_dismissal (project_id, tool, category, fingerprint, reason) VALUES ($1, 'sem', '', 'b', 'no aplica')`, p.ID)
}

func seguridadFixture(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	f.a.SetTools(api.Tools{Deps: &deps.Service{Q: f.q, Pool: f.pool, Authz: authz.New(f.q)}, Analysis: &analysis.Service{Q: f.q, Pool: f.pool}})
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q), Pool: f.pool})
	f.a.SetSecrets(&claves.Service{Q: f.q})
	sembrarSeguridad(t, f, f.priv, "critical")
	sembrarSeguridad(t, f, f.pub, "low")
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO path_current (project_id, path, name_lower, tx, live)
		VALUES ($1, 'SECURITY.md', 'security.md', 1, true)`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	return f
}

// Quien solo lee ve la política y nada más: ni cifras ni ceros. Quien no lee el proyecto no sabe que existe.
func TestEstadoDeSeguridadDeUnProyecto(t *testing.T) {
	f := seguridadFixture(t)
	const pub, priv = "/api/v1/projects/acme/abierto/security-overview", "/api/v1/projects/acme/cerrado/security-overview"
	lector := f.token(t, f.ana, f.ana, authz.ProjectRead)
	for name, x := range map[string]struct{ path, token string }{"anónimo": {pub, ""}, "token de solo leer": {pub, lector}, "token de solo leer en privado": {priv, lector}} {
		code, obj, _, _ := f.get(x.path, x.token)
		if code != 200 || obj["detail"] != false || obj["dependency_alerts"] != nil || obj["security_findings"] != nil ||
			obj["secrets"] != nil || obj["security_analyzed"] != nil || obj["dependencies_checked"] != nil {
			t.Errorf("%s: %d %v", name, code, obj)
		}
	}
	if _, obj, _, _ := f.get(pub, ""); fmt.Sprint(obj["policy"]) != "map[path:SECURITY.md present:true]" {
		t.Errorf("política: %v", obj["policy"])
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)
	for _, token := range []string{"", beto} {
		if code, obj, _, _ := f.get(priv, token); code != 404 {
			t.Errorf("sin acceso al privado: %d %v", code, obj)
		}
	}
	code, obj, _, _ := f.get(priv, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand))
	got := fmt.Sprint(obj["dependency_alerts"], obj["security_findings"], obj["secrets"], obj["policy"])
	want := "map[critical:1 high:0 low:0 medium:0 total:1 unknown:0] map[critical:0 high:1 low:0 medium:0 total:1 unknown:0] map[detecting:true held:1 open:1] map[present:false]"
	if code != 200 || obj["detail"] != true || obj["security_analyzed"] != true || obj["dependencies_checked"] != false || got != want {
		t.Errorf("con el detalle: %d %v %s", code, obj["detail"], got)
	}
}

// El de la organización no nombra ni cuenta los proyectos donde quien llama no puede entrar cambios.
func TestEstadoDeSeguridadDeLaOrganizacion(t *testing.T) {
	f := seguridadFixture(t)
	const path = "/api/v1/orgs/acme/security-overview"
	if code, _, _, _ := f.get(path, ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.ProjectRead)); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("sin poder entrar cambios: %d %v", code, obj)
	}
	code, _, arr, _ := f.get(path, f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand))
	if code != 200 || fmt.Sprint(slugs(arr, "project")) != "[acme/abierto acme/cerrado]" {
		t.Fatalf("quien puede en los dos: %d %v", code, arr)
	}
	code, obj, arr, _ := f.get(path, f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand))
	if code != 200 || fmt.Sprint(slugs(arr, "project")) != "[acme/abierto]" || obj["next_cursor"] != nil {
		t.Fatalf("sin acceso al privado: %d %v", code, obj)
	}
}

// El CSV sigue las mismas reglas: sin celdas de lo que no se ve y sin filas de proyectos ajenos.
func TestExportarElEstadoDeSeguridad(t *testing.T) {
	f := seguridadFixture(t)
	const org = "/api/v1/orgs/acme/security-overview?format=csv"
	csv := func(path, token string) (int, []string) {
		code, body := f.sendFile("GET", path, token, "", "")
		return code, strings.Split(strings.TrimSpace(body), "\n")
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)
	code, lines := csv(org, beto)
	if code != 200 || len(lines) != 2 || !strings.HasPrefix(lines[1], "acme/abierto,true,") || strings.Contains(strings.Join(lines, "\n"), "cerrado") {
		t.Fatalf("la organización sin el privado: %d %q", code, lines)
	}
	code, lines = csv("/api/v1/projects/acme/abierto/security-overview?format=csv", "")
	if code != 200 || len(lines) != 2 || lines[1] != "acme/abierto,false,,,,,,,,,,,,,,,,,,true,SECURITY.md," {
		t.Fatalf("anónimo: %d %q", code, lines)
	}
	if code, _ := csv("/api/v1/projects/acme/cerrado/security-overview?format=csv", beto); code != 404 {
		t.Fatalf("privado ajeno: %d", code)
	}
	if code, _ := csv("/api/v1/orgs/acme/security-overview?format=xml", beto); code != 400 {
		t.Fatalf("formato inventado: %d", code)
	}
}
