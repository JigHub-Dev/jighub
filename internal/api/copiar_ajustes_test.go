package api_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Copiar ajustes: cada destino pide poder cambiarlo, comprobado al aplicar; con dry_run no cambia nada; no quita nada; y no
// dice que existe lo que quien pide no ve. docs/diseno/copiar-ajustes.md.
func TestCopiarAjustesPermisos(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	az := authz.New(f.q)
	f.a = api.New(api.Deps{Q: f.q, Authz: az, Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	f.h = f.a

	mkProject := func(slug, visibility, anaRole string) store.Project {
		p, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		if anaRole != "" {
			if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: p.ID, UserID: &f.ana.ID, Role: anaRole}); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	dest := mkProject("destino", "private", "maintainer")
	old := mkProject("archivado", "private", "maintainer")
	hidden := mkProject("ajeno", "private", "")
	if _, err := f.pool.Exec(ctx, "UPDATE projects SET archived_at = now() WHERE id = $1", old.ID); err != nil {
		t.Fatal(err)
	}

	// El origen: una etiqueta propia, la wiki apagada, una referencia y una propiedad. El destino tiene además una etiqueta
	// suya, que se queda.
	lbl := labels.New(f.q, nil)
	at := func(p store.Project) conv.Project {
		return conv.Project{ID: p.ID, OrgID: f.org.ID, OrgSlug: "acme", Slug: p.Slug}
	}
	if _, err := lbl.Create(ctx, at(f.priv), false, labels.Input{Name: "pagos", Color: "dc2626"}); err != nil {
		t.Fatal(err)
	}
	if _, err := lbl.Create(ctx, at(dest), false, labels.Input{Name: "solo-aqui", Color: "2563eb"}); err != nil {
		t.Fatal(err)
	}
	ana := f.caller(f.ana)
	if _, err := f.acc.SetProjectSections(ctx, ana, f.priv, true, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.acc.AddProjectAutolink(ctx, ana, f.priv, "JIRA-", "https://ejemplo.atlassian.net/browse/JIRA-<num>"); err != nil {
		t.Fatal(err)
	}
	olga, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "olga", DisplayName: "olga"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: olga.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	team, err := f.acc.CreateProperty(ctx, f.caller(olga), f.org, accounts.PropertyInput{Name: "equipo", Kind: accounts.PropertyText})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.acc.SetProjectProperties(ctx, ana, f.priv, map[uuid.UUID]string{team.ID: "cobros"}); err != nil {
		t.Fatal(err)
	}

	count := func(query string, args ...any) (n int) {
		if err := f.pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	touched := func(p store.Project) int {
		return count(`SELECT (SELECT count(*) FROM labels WHERE project_id = $1 AND name = 'pagos')
			+ (SELECT count(*) FROM project_autolinks WHERE project_id = $1)
			+ (SELECT count(*) FROM project_property_values WHERE project_id = $1)
			+ (SELECT count(*) FROM projects WHERE id = $1 AND wiki_off)`, p.ID)
	}

	perms := []authz.Action{authz.ProjectRead, authz.ProjectSettings}
	tok := f.token(t, f.ana, f.ana, perms...)
	const url = "/api/v1/orgs/acme/settings-copy"
	const all = `["labels","sections","autolinks","properties"]`
	body := func(source, targets, kinds string, dry bool) string {
		return fmt.Sprintf(`{"source":%q,"projects":%s,"settings":%s,"dry_run":%t}`, source, targets, kinds, dry)
	}
	results := func(obj map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		list, _ := obj["results"].([]any)
		for _, x := range list {
			m := x.(map[string]any)
			out[m["project"].(string)] = m
		}
		return out
	}
	const targets = `["destino","archivado","ajeno","abierto","no-existe","cerrado"]`

	code, obj, _ := f.send("POST", url, tok, body("cerrado", targets, all, true))
	if code != 200 || obj["applied"] != false {
		t.Fatalf("vista previa: %d %v", code, obj)
	}
	res := results(obj)
	if n := len(res["destino"]["changes"].([]any)); n != 4 {
		t.Fatalf("cambios previstos: %v", res["destino"])
	}
	if touched(dest) != 0 {
		t.Fatal("la vista previa cambió algo")
	}
	if on := res["destino"]["sections_turned_on"].([]any); len(on) != 0 {
		t.Fatalf("apagar no es encender: %v", on)
	}
	// Lo que no ve responde como lo que no existe.
	if res["ajeno"]["error"] != res["no-existe"]["error"] || res["ajeno"]["error"] == nil {
		t.Fatalf("revela el privado: %v / %v", res["ajeno"], res["no-existe"])
	}
	for _, slug := range []string{"archivado", "abierto", "cerrado"} {
		if res[slug]["error"] == nil {
			t.Fatalf("%s se iba a tocar: %v", slug, res[slug])
		}
	}

	// Un token sin project.settings no cambia ningún destino.
	if code, obj, _ := f.send("POST", url, f.token(t, f.ana, f.ana, authz.ProjectRead), body("cerrado", `["destino"]`, `["labels","sections"]`, false)); code != 200 || results(obj)["destino"]["error"] == nil {
		t.Fatalf("token sin permiso: %d %v", code, obj)
	}
	// Beto no administra nada ni ve el origen privado; las referencias de un origen que no administra tampoco salen.
	beto := f.token(t, f.beto, f.beto, perms...)
	if code, obj, _ := f.send("POST", url, beto, body("cerrado", `["abierto"]`, `["labels"]`, false)); code != 404 {
		t.Fatalf("origen que no ve: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", url, beto, body("abierto", `["destino"]`, `["autolinks"]`, false)); code != 403 {
		t.Fatalf("referencias sin administrar el origen: %d %v", code, obj)
	}
	// Un agente con el permiso en su token: en un destino donde no puede, nada; sin project.settings, nada.
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.Project{f.priv, dest, hidden} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: p.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	bot := f.token(t, f.bot, f.ana, perms...)
	if code, obj, _ := f.send("POST", url, f.token(t, f.bot, f.ana, authz.ProjectRead), body("cerrado", `["destino"]`, `["labels"]`, false)); code != 403 {
		t.Fatalf("agente sin permiso: %d %v", code, obj)
	}
	// «ajeno»: el agente es mantenedor, pero quien responde por él no puede.
	if code, obj, _ := f.send("POST", url, bot, body("cerrado", `["destino","ajeno"]`, `["labels"]`, false)); code != 403 {
		t.Fatalf("responsable sin permiso: %d %v", code, obj)
	}
	if touched(dest) != 0 || touched(hidden) != 0 {
		t.Fatal("una petición negada a un agente cambió algo")
	}
	code, obj, _ = f.send("POST", url, bot, body("cerrado", `["destino"]`, `["sections"]`, false))
	if code != 200 || len(results(obj)["destino"]["changes"].([]any)) != 0 || !strings.Contains(fmt.Sprint(obj["notes"]), "no se copian para un agente") {
		t.Fatalf("sección excluida: %d %v", code, obj)
	}
	if touched(dest) != 0 {
		t.Fatal("se copió una sección para un agente sin la marca")
	}
	// Con la marca se copian: se apaga y se enciende lo vacío; la apagada que guarda un issue la enciende una persona.
	sec := mkProject("secciones", "private", "maintainer")
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: sec.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{"UPDATE projects SET issues_off = true, discussions_on = false WHERE id = $1",
		"INSERT INTO issues (project_id, number, title, author_name, author_kind) VALUES ($1, 1, 'guardado', 'ana', 'user')"} {
		if _, err := f.pool.Exec(ctx, sql, sec.ID); err != nil {
			t.Fatal(err)
		}
	}
	marked := f.token(t, f.bot, f.ana, append(slices.Clone(perms), authz.ProjectSections)...)
	code, obj, _ = f.send("POST", url, marked, body("cerrado", `["secciones"]`, `["sections"]`, true))
	if got := fmt.Sprint(results(obj)["secciones"]); code != 200 || !strings.Contains(got, "Wiki: se apaga") || !strings.Contains(got, "Discusiones: se enciende") ||
		!strings.Contains(got, "pide una persona") || strings.Contains(got, "Issues: se enciende") {
		t.Fatalf("secciones con la marca: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", url, marked, body("cerrado", `["secciones"]`, `["sections"]`, false))
	if code != 200 || count(`SELECT count(*) FROM projects WHERE id = $1 AND wiki_off AND issues_off`, sec.ID) != 1 {
		t.Fatalf("aplicar secciones: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", url, bot, body("cerrado", `["destino"]`, `["labels"]`, true))
	if code != 200 || len(results(obj)["destino"]["changes"].([]any)) != 1 {
		t.Fatalf("agente con permiso, ensayo: %d %v", code, obj)
	}
	// Quien no es de la organización no llega.
	fuera, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "fuera"})
	if err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("POST", url, f.token(t, fuera, fuera, perms...), body("abierto", `["destino"]`, `["sections"]`, false)); code != 404 {
		t.Fatalf("desde fuera: %d %v", code, obj)
	}
	many := `["p0"`
	for i := 1; i <= 30; i++ {
		many += fmt.Sprintf(`,"p%d"`, i)
	}
	if code, obj, _ := f.send("POST", url, tok, body("cerrado", many+"]", `["labels"]`, false)); code != 400 || !strings.Contains(fmt.Sprint(obj), "30") {
		t.Fatalf("tope: %d %v", code, obj)
	}
	if touched(dest) != 0 {
		t.Fatal("una petición rechazada cambió algo")
	}

	// Aplicar: el destino cambia, los demás no, lo suyo se queda y queda en la auditoría.
	code, obj, _ = f.send("POST", url, tok, body("cerrado", targets, all, false))
	if code != 200 || obj["applied"] != true {
		t.Fatalf("aplicar: %d %v", code, obj)
	}
	if res = results(obj); len(res["destino"]["changes"].([]any)) != 4 || len(res["destino"]["failed"].([]any)) != 0 {
		t.Fatalf("destino: %v", res["destino"])
	}
	if n := touched(dest); n != 4 {
		t.Fatalf("en el destino hay %d de 4", n)
	}
	for _, p := range []store.Project{old, hidden, f.pub} {
		if touched(p) != 0 {
			t.Fatalf("se tocó %s", p.Slug)
		}
	}
	if count(`SELECT count(*) FROM labels WHERE project_id = $1 AND name = 'solo-aqui'`, dest.ID) != 1 {
		t.Fatal("se quitó una etiqueta del destino")
	}
	if count(`SELECT count(*) FROM audit_events WHERE action = $1 AND resource_id = 'destino'`, audit.ProjectSettingsCopied) != 1 ||
		count(`SELECT count(*) FROM audit_events WHERE action = $1 AND resource_id = 'destino'`, audit.ProjectAutolinkAdded) != 1 {
		t.Fatal("falta la auditoría del destino")
	}
	// Copiado por un agente queda anotado con él y con quien responde.
	if _, err := lbl.Create(ctx, at(f.priv), false, labels.Input{Name: "del-agente", Color: "16a34a"}); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("POST", url, bot, body("cerrado", `["destino"]`, `["labels"]`, false)); code != 200 || len(results(obj)["destino"]["changes"].([]any)) != 1 {
		t.Fatalf("agente, aplicar: %d %v", code, obj)
	}
	if count(`SELECT count(*) FROM audit_events WHERE action = $1 AND resource_id = 'destino' AND actor_id = $2 AND on_behalf_of = $3`, audit.ProjectSettingsCopied, f.bot.ID, f.ana.ID) != 1 {
		var diag string
		_ = f.pool.QueryRow(ctx, `SELECT coalesce(string_agg(action || ' ' || coalesce(actor_id::text, '-') || ' ' || coalesce(on_behalf_of::text, '-') || ' ' || resource_id, '; '), '') FROM audit_events WHERE action = $1`, audit.ProjectSettingsCopied).Scan(&diag)
		t.Fatalf("la auditoría no dice el agente y su responsable: bot=%s ana=%s: %s", f.bot.ID, f.ana.ID, diag)
	}
	// Repetido no cambia nada.
	if code, obj, _ := f.send("POST", url, tok, body("cerrado", `["destino"]`, all, false)); code != 200 || len(results(obj)["destino"]["changes"].([]any)) != 0 {
		t.Fatalf("repetir: %d %v", code, obj)
	}
	// Encender una sección que el destino tenía apagada se dice aparte, y con dry_run no se enciende.
	if _, err := f.acc.SetProjectSections(ctx, ana, dest, false, false, true); err != nil {
		t.Fatal(err)
	}
	code, obj, _ = f.send("POST", url, tok, body("cerrado", `["destino"]`, `["sections"]`, true))
	if code != 200 {
		t.Fatalf("encender, vista previa: %d %v", code, obj)
	}
	if on := results(obj)["destino"]["sections_turned_on"].([]any); len(on) != 1 || on[0] != "issues" {
		t.Fatalf("no dice que enciende los issues: %v", on)
	}
	if count(`SELECT count(*) FROM projects WHERE id = $1 AND issues_off`, dest.ID) != 1 {
		t.Fatal("la vista previa encendió los issues")
	}
	// Al aplicar solo se enciende lo avisado: sin lista, o con otra sección u otro proyecto, sigue apagada y lo dice.
	apply := func(turnOn string) map[string]any {
		code, obj, _ := f.send("POST", url, tok, fmt.Sprintf(`{"source":"cerrado","projects":["destino"],"settings":["sections"],"sections_to_turn_on":%s}`, turnOn))
		if code != 200 {
			t.Fatalf("aplicar con %s: %d %v", turnOn, code, obj)
		}
		return results(obj)["destino"]
	}
	for _, turnOn := range []string{`{}`, `{"destino":["wiki"]}`, `{"abierto":["issues"]}`} {
		got := apply(turnOn)
		if len(got["sections_turned_on"].([]any)) != 0 || !strings.Contains(fmt.Sprint(got["skipped"]), "sigue apagada") {
			t.Fatalf("con %s: %v", turnOn, got)
		}
		if count(`SELECT count(*) FROM projects WHERE id = $1 AND issues_off`, dest.ID) != 1 {
			t.Fatalf("con %s se encendieron los issues sin avisar", turnOn)
		}
	}
	if got := apply(`{"destino":["issues"]}`); len(got["sections_turned_on"].([]any)) != 1 {
		t.Fatalf("lo avisado no se encendió: %v", got)
	}
	if count(`SELECT count(*) FROM projects WHERE id = $1 AND issues_off`, dest.ID) != 0 {
		t.Fatal("los issues siguen apagados")
	}
	if code, obj, _ := f.send("POST", url, tok, `{"source":"cerrado","projects":["destino"],"settings":["sections"],"sections_to_turn_on":{"destino":["codigo"]}}`); code != 400 {
		t.Fatalf("sección desconocida: %d %v", code, obj)
	}
}
