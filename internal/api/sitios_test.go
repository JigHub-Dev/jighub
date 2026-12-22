package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/sites"
	"jighub/internal/store"
)

func TestSitiosAPI(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	base := "/api/v1/projects/acme/cerrado/site"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	// Sin dominio de sitios las rutas no existen.
	if code, _, _, _ := f.get(base, maint); code != 404 {
		t.Fatalf("sin sitios: %d", code)
	}
	offMeanwhile := false // otra petición apaga el sitio mientras el PUT mira la carpeta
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
	})
	code, obj, _, _ := f.get(base, maint)
	if code != 200 || obj["enabled"] != false || obj["url"] != "https://cerrado--acme.paginas.test" || obj["publish"] != "verde" {
		t.Fatalf("leer: %d %v", code, obj)
	}
	// Quien no tiene ajustes no lo lee; quien no ve el proyecto ni sabe que existe.
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectSettings)
	if code, _, _, _ := f.get(base, beto); code != 404 {
		t.Errorf("privado para quien no lo ve: %d", code)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/abierto/site", beto); code != 403 {
		t.Errorf("sin permiso de ajustes: %d", code)
	}
	if code, obj, _ := f.send("PUT", base, maint, `{"publish":"tronco"}`); code != 403 || errCode(obj) != "web_only" {
		t.Fatalf("encender es de la web: %d %v", code, obj)
	}
	if _, err := f.q.SaveProjectSite(ctx, store.SaveProjectSiteParams{ProjectID: f.priv.ID, Label: sites.Label("acme", "cerrado", f.priv.ID), Mode: sites.ModeGreen, EnabledBy: &f.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, obj, _ := f.send("PUT", base, bot, `{"publish":"tronco"}`); code != 403 {
		t.Errorf("un agente no cambia el sitio: %d %v", code, obj)
	}
	for _, body := range []string{`{"publish":"siempre"}`, `{"folder":"../x"}`, `{"folder":"nada"}`} {
		if code, obj, _ := f.send("PUT", base, maint, body); code != 422 {
			t.Errorf("%s: %d %v", body, code, obj)
		}
	}
	if code, obj, _ := f.send("PUT", base, maint, `{"folder":"/docs/","publish":"tronco"}`); code != 200 || obj["folder"] != "docs" || obj["publish"] != "tronco" {
		t.Fatalf("cambiar: %d %v", code, obj)
	}
	// Apagar mientras un PUT está a medias gana: el PUT no vuelve a encender.
	offMeanwhile = true
	if code, obj, _ := f.send("PUT", base, maint, `{"folder":"otra"}`); code != 403 || errCode(obj) != "web_only" {
		t.Errorf("PUT a la vez que se apaga: %d %v", code, obj)
	}
	offMeanwhile = false
	if code, obj, _, _ := f.get(base, maint); code != 200 || obj["enabled"] != false || obj["folder"] != "docs" {
		t.Errorf("sigue apagado y sin cambios: %d %v", code, obj)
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
