package api_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestSitiosAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	base := "/api/v1/projects/acme/cerrado/site"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectVisibility)
	// Sin dominio de sitios las rutas no existen.
	if code, _, _, _ := f.get(base, maint); code != 404 {
		t.Fatalf("sin sitios: %d", code)
	}
	offMeanwhile := false // otra petición apaga el sitio mientras el PUT mira la carpeta
	serving := api.SiteServing{Tip: 9, Published: 7, VerifyOn: true, LoginRequired: true}
	f.a.SetSites(api.SiteTools{
		URL:       func(label string) string { return "https://" + label + ".paginas.test" },
		Withdrawn: func(context.Context, store.Project) (bool, error) { return false, nil },
		FolderCheck: func(ctx context.Context, p store.Project, folder string) (uint64, bool, error) {
			if offMeanwhile {
				if _, err := f.q.DisableProjectSite(ctx, p.ID); err != nil {
					return 0, false, err
				}
			}
			return 7, folder == "nada", nil
		},
		Serving: func(context.Context, store.Project, string, string) (api.SiteServing, error) { return serving, nil },
	})
	code, obj, _, _ := f.get(base, maint)
	if code != 200 || obj["enabled"] != false || obj["url"] != "https://cerrado--acme.paginas.test" || obj["publish"] != "verde" {
		t.Fatalf("leer: %d %v", code, obj)
	}
	// Quien no tiene ajustes no lo lee; quien no ve el proyecto ni sabe que existe.
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectVisibility)
	if code, _, _, _ := f.get(base, beto); code != 404 {
		t.Errorf("privado para quien no lo ve: %d", code)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/abierto/site", beto); code != 403 {
		t.Errorf("sin permiso de ajustes: %d", code)
	}
	role := func(project, user uuid.UUID, r string) {
		t.Helper()
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: project, UserID: &user, Role: r}); err != nil {
			t.Fatal(err)
		}
	}
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectVisibility)
	// Un agente sin el permiso en su token, o sin el rol, no enciende.
	role(f.priv.ID, f.bot.ID, "maintainer")
	if code, obj, _ := f.send("PUT", base, f.token(t, f.bot, f.ana, authz.ProjectRead), `{}`); code != 403 {
		t.Errorf("agente sin project.visibility: %d %v", code, obj)
	}
	role(f.priv.ID, f.bot.ID, "contributor")
	if code, obj, _ := f.send("PUT", base, bot, `{}`); code != 403 {
		t.Errorf("agente que no mantiene: %d %v", code, obj)
	}
	// Aunque el agente mantenga, no pasa de lo que puede quien responde por él.
	role(f.pub.ID, f.bot.ID, "maintainer")
	if code, obj, _ := f.send("PUT", "/api/v1/projects/acme/abierto/site", bot, `{}`); code != 403 {
		t.Errorf("agente por encima de su responsable: %d %v", code, obj)
	}
	// El agente de otro dueño: el privado no existe para él y en el público no tiene ajustes.
	other, err := f.acc.CreateAgent(ctx, f.caller(f.beto), accounts.AgentInput{Handle: "claude-beto"})
	if err != nil {
		t.Fatal(err)
	}
	foreign := f.token(t, other, f.beto, authz.ProjectRead, authz.ProjectVisibility)
	if code, obj, _ := f.send("PUT", base, foreign, `{}`); code != 404 {
		t.Errorf("agente de otro dueño en el privado: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", "/api/v1/projects/acme/abierto/site", foreign, `{}`); code != 403 {
		t.Errorf("agente de otro dueño en el público: %d %v", code, obj)
	}
	for _, id := range []uuid.UUID{f.priv.ID, f.pub.ID} {
		if row, err := f.q.GetProjectSite(ctx, id); err == nil && row.Enabled {
			t.Fatal("un rechazo dejó un sitio encendido")
		}
	}
	role(f.priv.ID, f.bot.ID, "maintainer")
	for _, body := range []string{`{"publish":"siempre"}`, `{"folder":"../x"}`, `{"folder":"nada"}`} {
		if code, obj, _ := f.send("PUT", base, bot, body); code != 422 {
			t.Errorf("%s: %d %v", body, code, obj)
		}
	}
	if code, obj, _ := f.send("PUT", base, bot, `{"enabled":false}`); code != 400 {
		t.Errorf("un campo que no existe no enciende: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", base, bot, `{}`); code != 200 || obj["enabled"] != true || obj["publish"] != "verde" || obj["folder"] != "" {
		t.Fatalf("el agente enciende: %d %v", code, obj)
	}
	var audited int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'site.enable' AND actor_id = $1`, f.bot.ID).Scan(&audited); err != nil || audited != 1 {
		t.Errorf("auditoría con el agente: %d %v", audited, err)
	}
	if code, obj, _ := f.send("PUT", base, bot, `{"folder":"/docs/","publish":"tronco"}`); code != 403 {
		t.Fatalf("el agente deja de exigir verde: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", base, bot, `{"folder":"/docs/"}`); code != 200 || obj["folder"] != "docs" || obj["publish"] != "verde" {
		t.Fatalf("cambiar: %d %v", code, obj)
	}
	// Qué @N se sirve y por qué no se ve o va atrasado.
	for _, c := range []struct {
		mode    string
		serving api.SiteServing
		problem string
	}{
		{"tronco", api.SiteServing{Tip: 9, Published: 9, VerifyOn: true}, ""},
		{"verde", api.SiteServing{Tip: 9, Published: 7, VerifyOn: true}, "behind"},
		{"verde", api.SiteServing{Tip: 9, VerifyOn: true}, "not_green"},
		{"verde", api.SiteServing{Tip: 9}, "verification_off"},
		{"verde", api.SiteServing{VerifyOn: true}, "empty"},
		{"tronco", api.SiteServing{Tip: 9, Published: 9, FolderMissing: true}, "folder_missing"},
		{"tronco", api.SiteServing{Tip: 9, Published: 9, NoIndex: true}, "no_index"},
	} {
		serving = c.serving
		if code, obj, _ := f.send("PUT", base, maint, `{"publish":"`+c.mode+`"}`); code != 200 {
			t.Fatalf("%s: %d %v", c.mode, code, obj)
		}
		_, obj, _, _ := f.get(base, maint)
		problem, _ := obj["problem"].(string)
		detail, _ := obj["detail"].(string)
		if problem != c.problem || (detail == "") != (c.problem == "") || obj["published"] != float64(c.serving.Published) {
			t.Errorf("%s %+v: %v", c.mode, c.serving, obj)
		}
	}
	// La vista previa de un @N ya en el tronco.
	serving = api.SiteServing{Tip: 9, Published: 9, VerifyOn: true}
	if _, obj, _, _ := f.get(base+"?at=@4", maint); obj["preview_url"] != "https://ver4--cerrado--acme.paginas.test" {
		t.Errorf("vista previa: %v", obj)
	}
	for _, at := range []string{"0", "nada", "10"} {
		if code, obj, _, _ := f.get(base+"?at="+at, maint); code != 422 {
			t.Errorf("?at=%s: %d %v", at, code, obj)
		}
	}
	// Apagar mientras un PUT está a medias gana: el PUT no vuelve a encender.
	offMeanwhile = true
	if code, obj, _ := f.send("PUT", base, maint, `{"folder":"otra"}`); code != 409 || errCode(obj) != "conflict" {
		t.Errorf("PUT a la vez que se apaga: %d %v", code, obj)
	}
	offMeanwhile = false
	if code, obj, _, _ := f.get(base, maint); code != 200 || obj["enabled"] != false || obj["folder"] != "docs" {
		t.Errorf("sigue apagado y sin cambios: %d %v", code, obj)
	}
	// Una persona también lo enciende por la API, y el agente lo apaga.
	if code, obj, _ := f.send("PUT", base, maint, `{}`); code != 200 || obj["enabled"] != true || obj["folder"] != "docs" {
		t.Errorf("volver a encender: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", base, bot, ""); code != 204 {
		t.Errorf("apagar por el agente: %d", code)
	}
	if _, err := f.q.BlockProjectSite(ctx, store.BlockProjectSiteParams{BlockedBy: &f.ana.ID, BlockedReason: "engaño", ProjectID: f.priv.ID}); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("PUT", base, maint, `{"publish":"verde"}`); code != 403 || errCode(obj) != "site_blocked" {
		t.Errorf("apagado por la administración: %d %v", code, obj)
	}
	if code, _, _ := f.send("DELETE", base, maint, ""); code != 204 {
		t.Errorf("apagar: %d", code)
	}
}
