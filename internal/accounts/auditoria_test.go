package accounts_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func tsDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func (e *env) search(t *testing.T, who store.User, org *store.Organization, f accounts.AuditFilter) []store.SearchAuditRow {
	t.Helper()
	rows, err := e.svc.SearchAudit(context.Background(), e.caller(who), org, f, 0, 200)
	if err != nil {
		t.Fatalf("SearchAudit: %v", err)
	}
	return rows
}

func actionsOf(rows []store.SearchAuditRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Action+":"+r.Result)
	}
	return out
}

func TestAuditoriaFiltros(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Un acceso denegado: un mantenedor intenta sumar un miembro.
	wantKind(t, e.svc.AddMember(ctx, e.caller(e.maint), e.org, "fuera", authz.RoleReader), accounts.KindForbidden, "mantenedor no suma miembros")

	all := e.search(t, e.owner, &e.org, accounts.AuditFilter{})
	if len(all) < 5 {
		t.Fatalf("pocos eventos: %v", actionsOf(all))
	}

	// Por actor (con o sin arroba).
	for _, h := range []string{"mante", "@mante"} {
		for _, r := range e.search(t, e.owner, &e.org, accounts.AuditFilter{Actor: h}) {
			if r.ActorHandle != "mante" {
				t.Fatalf("filtro por actor %q devolvió %q", h, r.ActorHandle)
			}
		}
	}
	if got := e.search(t, e.owner, &e.org, accounts.AuditFilter{Actor: "nadie"}); len(got) != 0 {
		t.Fatalf("un actor inexistente no devuelve nada: %v", actionsOf(got))
	}
	// Por acción.
	got := e.search(t, e.owner, &e.org, accounts.AuditFilter{Action: audit.MemberAdded})
	if len(got) != 3 {
		t.Fatalf("org.member.added: %v", actionsOf(got))
	}
	// Por resultado.
	den := e.search(t, e.owner, &e.org, accounts.AuditFilter{Result: audit.Denied})
	if len(den) != 1 || den[0].Action != audit.AccessDenied || den[0].ActorHandle != "mante" {
		t.Fatalf("denegados: %v", actionsOf(den))
	}
	if got := e.search(t, e.owner, &e.org, accounts.AuditFilter{Result: audit.Failed}); len(got) != 0 {
		t.Fatalf("sin errores: %v", actionsOf(got))
	}
	if _, err := e.svc.SearchAudit(ctx, e.caller(e.owner), &e.org, accounts.AuditFilter{Result: "raro"}, 0, 10); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("resultado inválido: %v", err)
	}
	// Por tipo e id de recurso.
	got = e.search(t, e.owner, &e.org, accounts.AuditFilter{ResourceKind: "user", ResourceID: "lector"})
	if len(got) != 1 || got[0].Action != audit.MemberAdded {
		t.Fatalf("recurso user/lector: %v", actionsOf(got))
	}
	// Texto libre sobre recurso y detalle.
	if got := e.search(t, e.owner, &e.org, accounts.AuditFilter{Text: "WEB"}); len(got) == 0 || got[0].Action != audit.ProjectCreated {
		t.Fatalf("texto en recurso (sin distinguir mayúsculas): %v", actionsOf(got))
	}
	if got := e.search(t, e.owner, &e.org, accounts.AuditFilter{Text: "maintainer"}); len(got) == 0 {
		t.Fatalf("texto en detalle: %v", actionsOf(got))
	}
	// Los comodines de LIKE no se interpretan.
	if got := e.search(t, e.owner, &e.org, accounts.AuditFilter{Text: "%"}); len(got) != 0 {
		t.Fatalf("el texto es literal: %v", actionsOf(got))
	}
}

func TestAuditoriaRangoDePaginasYPoda(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	old := time.Now().AddDate(0, -3, -5)
	if err := e.q.EnsureAuditPartition(ctx, tsDate(old)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO audit_events (at, org_id, action, resource_kind, resource_id) VALUES ($1, $2, 'org.created', 'org', 'antiguo')`, old, e.org.ID); err != nil {
		t.Fatal(err)
	}
	// Por defecto, solo los últimos 30 días.
	if got := e.search(t, e.owner, &e.org, accounts.AuditFilter{ResourceID: "antiguo"}); len(got) != 0 {
		t.Fatalf("lo antiguo queda fuera de la ventana por defecto: %v", actionsOf(got))
	}
	got := e.search(t, e.owner, &e.org, accounts.AuditFilter{ResourceID: "antiguo", From: old.AddDate(0, 0, -1), Until: old.AddDate(0, 0, 1)})
	if len(got) != 1 {
		t.Fatalf("con rango explícito aparece: %v", actionsOf(got))
	}
	if _, err := e.svc.SearchAudit(ctx, e.caller(e.owner), &e.org, accounts.AuditFilter{From: time.Now(), Until: time.Now().Add(-time.Hour)}, 0, 10); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("rango al revés: %v", err)
	}

	// La consulta con rango solo toca las particiones del rango (poda en planificación con literales).
	var plan string
	rows, err := e.pool.Query(ctx, fmt.Sprintf(`EXPLAIN SELECT id FROM audit_events WHERE at >= '%s' AND at < '%s'`, time.Now().AddDate(0, 0, -30).Format("2006-01-02"), time.Now().AddDate(0, 0, 1).Format("2006-01-02")))
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var l string
		_ = rows.Scan(&l)
		plan += l + "\n"
	}
	rows.Close()
	if strings.Contains(plan, "audit_events_"+old.Format("2006_01")) {
		t.Fatalf("el plan lee la partición antigua:\n%s", plan)
	}

	// Paginación por id: dos páginas disjuntas que juntas son todo.
	all := e.search(t, e.owner, &e.org, accounts.AuditFilter{})
	p1, err := e.svc.SearchAudit(ctx, e.caller(e.owner), &e.org, accounts.AuditFilter{}, 0, 3)
	if err != nil || len(p1) != 3 {
		t.Fatalf("página 1: %d %v", len(p1), err)
	}
	p2, err := e.svc.SearchAudit(ctx, e.caller(e.owner), &e.org, accounts.AuditFilter{}, p1[2].ID, 200)
	if err != nil || len(p1)+len(p2) != len(all) || p2[0].ID >= p1[2].ID {
		t.Fatalf("página 2: %d+%d de %d %v", len(p1), len(p2), len(all), err)
	}
}

func TestAuditoriaPermisosYAlcance(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other, err := e.svc.CreateOrg(ctx, e.caller(e.admin), "otra", "Otra", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AddMember(ctx, e.caller(e.admin), other, e.outsider.Handle, authz.RoleOwner); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(e.outsider), other, true); err != nil {
		t.Fatal(err)
	}
	// Un evento de la instalación, sin organización.
	if err := audit.Write(ctx, e.q, audit.Event{Action: audit.LoginFailed, Result: audit.Denied, IP: "198.51.100.9", Detail: map[string]any{"motivo": "prueba"}}); err != nil {
		t.Fatal(err)
	}

	// Mantenedor y lector no leen ni exportan la auditoría de su organización.
	for _, u := range []store.User{e.maint, e.reader} {
		if _, err := e.svc.SearchAudit(ctx, e.caller(u), &e.org, accounts.AuditFilter{}, 0, 10); accounts.KindOf(err) != accounts.KindForbidden {
			t.Fatalf("%s no lee la auditoría: %v", u.Handle, err)
		}
		if _, err := e.svc.OpenAuditExport(ctx, e.caller(u), &e.org, accounts.AuditFilter{}, "csv"); accounts.KindOf(err) != accounts.KindForbidden {
			t.Fatalf("%s no exporta: %v", u.Handle, err)
		}
	}
	// El dueño de otra organización no ve la tuya y solo ve la suya.
	if _, err := e.svc.SearchAudit(ctx, e.caller(e.outsider), &e.org, accounts.AuditFilter{}, 0, 10); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("dueño ajeno: %v", err)
	}
	if _, err := e.svc.OpenAuditExport(ctx, e.caller(e.outsider), &e.org, accounts.AuditFilter{}, "jsonl"); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("dueño ajeno exporta: %v", err)
	}
	for _, r := range e.search(t, e.outsider, &other, accounts.AuditFilter{}) {
		if r.OrgID == nil || *r.OrgID != other.ID {
			t.Fatalf("la auditoría de «otra» trae un evento de otro sitio: %s", r.Action)
		}
	}
	// Ningún dueño ve la auditoría de toda la instalación; el administrador sí, con los eventos sin organización.
	if _, err := e.svc.SearchAudit(ctx, e.caller(e.owner), nil, accounts.AuditFilter{}, 0, 10); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("un dueño no ve toda la instalación: %v", err)
	}
	if _, err := e.svc.OpenAuditExport(ctx, e.caller(e.owner), nil, accounts.AuditFilter{}, "csv"); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("un dueño no exporta toda la instalación: %v", err)
	}
	inst := e.search(t, e.admin, nil, accounts.AuditFilter{})
	orgs := map[string]bool{}
	sinOrg := false
	for _, r := range inst {
		orgs[r.OrgSlug] = true
		sinOrg = sinOrg || (r.OrgID == nil && r.Action == audit.LoginFailed)
	}
	if !orgs["acme"] || !orgs["otra"] || !sinOrg {
		t.Fatalf("el administrador ve todo: orgs %v, sin organización %v", orgs, sinOrg)
	}
	// El administrador también lee la de una organización concreta.
	if len(e.search(t, e.admin, &e.org, accounts.AuditFilter{})) == 0 {
		t.Fatal("el administrador lee la auditoría de acme")
	}
	// Los intentos denegados quedan anotados.
	if got := e.search(t, e.admin, nil, accounts.AuditFilter{Action: audit.AccessDenied, Result: audit.Denied}); len(got) < 4 {
		t.Fatalf("accesos denegados anotados: %v", actionsOf(got))
	}
}

func TestAuditoriaExportacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	x, err := e.svc.OpenAuditExport(ctx, e.caller(e.owner), &e.org, accounts.AuditFilter{Action: audit.MemberAdded}, "csv")
	if err != nil {
		t.Fatal(err)
	}
	if x.Total != 3 || x.Truncated {
		t.Fatalf("total %d, truncado %v", x.Total, x.Truncated)
	}
	n := 0
	if err := x.Each(ctx, func(r store.SearchAuditRow) error { n++; return nil }); err != nil || n != 3 {
		t.Fatalf("filas %d: %v", n, err)
	}
	// La exportación misma queda auditada, con sus filtros, y no se cuenta dentro de lo exportado.
	ev := e.search(t, e.owner, &e.org, accounts.AuditFilter{Action: audit.Exported})
	if len(ev) != 1 || ev[0].ActorHandle != "dueno" || ev[0].ResourceKind != "audit" {
		t.Fatalf("evento de exportación: %v", actionsOf(ev))
	}
	var d map[string]any
	_ = json.Unmarshal(ev[0].Detail, &d)
	if d["formato"] != "csv" || d["filas"] != float64(3) || d["acción"] != audit.MemberAdded || d["truncado"] != false {
		t.Fatalf("detalle del evento: %v", d)
	}
	x2, err := e.svc.OpenAuditExport(ctx, e.caller(e.owner), &e.org, accounts.AuditFilter{}, "jsonl")
	if err != nil {
		t.Fatal(err)
	}
	exported := 0
	if err := x2.Each(ctx, func(r store.SearchAuditRow) error {
		if r.Action == audit.Exported {
			exported++
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if exported != 1 { // solo la exportación anterior, no la que está en curso
		t.Fatalf("eventos de exportación dentro de la exportación: %d", exported)
	}
	if _, err := e.svc.OpenAuditExport(ctx, e.caller(e.owner), &e.org, accounts.AuditFilter{}, "xml"); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("formato desconocido: %v", err)
	}
}

func TestAuditoriaExportacionConTope(t *testing.T) {
	if testing.Short() {
		t.Skip("inserta más de 100000 filas")
	}
	e := newEnv(t)
	ctx := context.Background()
	extra := accounts.AuditExportCap + 500
	if _, err := e.pool.Exec(ctx, `INSERT INTO audit_events (org_id, action, resource_kind, resource_id) SELECT $1, 'project.updated', 'project', 'p' || g FROM generate_series(1, $2) g`, e.org.ID, extra); err != nil {
		t.Fatal(err)
	}
	// Sin estadísticas, lo recién insertado se consulta con planes que ninguna base en uso haría.
	if _, err := e.pool.Exec(ctx, "ANALYZE audit_events"); err != nil {
		t.Fatal(err)
	}
	x, err := e.svc.OpenAuditExport(ctx, e.caller(e.owner), &e.org, accounts.AuditFilter{Action: audit.ProjectUpdated}, "jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if x.Total != accounts.AuditExportCap || !x.Truncated {
		t.Fatalf("total %d truncado %v", x.Total, x.Truncated)
	}
	n := 0
	var last int64
	if err := x.Each(ctx, func(r store.SearchAuditRow) error {
		if last != 0 && r.ID >= last {
			t.Fatalf("orden: %d tras %d", r.ID, last)
		}
		last = r.ID
		n++
		return nil
	}); err != nil || n != accounts.AuditExportCap {
		t.Fatalf("filas %d: %v", n, err)
	}
	ev := e.search(t, e.owner, &e.org, accounts.AuditFilter{Action: audit.Exported})
	var d map[string]any
	_ = json.Unmarshal(ev[0].Detail, &d)
	if d["truncado"] != true || d["filas"] != float64(accounts.AuditExportCap) {
		t.Fatalf("el evento anota el truncado: %v", d)
	}
}

// Nada que parezca un secreto sale de la auditoría, ni en la búsqueda ni en la exportación.
func TestAuditoriaSinSecretos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	invToken, _, err := e.svc.CreateInvitation(ctx, e.caller(e.owner), e.org, authz.RoleReader, "para ana")
	if err != nil {
		t.Fatal(err)
	}
	pat := "jh_pat_" + strings.Repeat("Ab3dE6gH", 6)
	jwt := "eyJhbGciOiJFZERTQSJ9.eyJzdWIiOiJ4In0.c2lnbmF0dXJh"
	if err := audit.Write(ctx, e.q, audit.Event{OrgID: &e.org.ID, ActorID: e.owner.ID, Action: audit.TokenCreated, ResourceKind: "token", ResourceID: pat, IP: "203.0.113.7",
		Detail: map[string]any{"token": pat, "nombre": "ci", "secreto": "hunter2", "anidado": map[string]any{"clave": "k", "nota": "usa " + jwt}}}); err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, r := range e.search(t, e.owner, &e.org, accounts.AuditFilter{}) {
		fmt.Fprintf(&all, "%s %s %s %s\n", r.Action, r.ResourceID, r.Detail, r.Ip)
	}
	x, err := e.svc.OpenAuditExport(ctx, e.caller(e.owner), &e.org, accounts.AuditFilter{}, "jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Each(ctx, func(r store.SearchAuditRow) error {
		fmt.Fprintf(&all, "%s %s %s\n", r.Action, r.ResourceID, r.Detail)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	out := all.String()
	for _, bad := range []string{invToken, pat, jwt, "hunter2", "Ab3dE6gHAb3dE6gH"} {
		if strings.Contains(out, bad) {
			t.Fatalf("la auditoría deja salir %q", bad)
		}
	}
	if !strings.Contains(out, "ci") || !strings.Contains(out, "[omitido]") {
		t.Fatalf("el resto del detalle se conserva: %s", out)
	}
}
