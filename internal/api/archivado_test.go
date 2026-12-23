package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// Un proyecto archivado es de solo lectura por la API: una ruta de cada familia que escribe, las lecturas y lo que es de la persona.
func TestProyectoArchivadoEsDeSoloLectura(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withChecks(t) // monta también lo de withTools: montarlo dos veces registra las rutas dos veces
	f.withCommunity()
	f.a.SetProposals(api.ProposalTools{})
	f.a.SetReleases(api.ReleaseTools{})
	base := "/api/v1/projects/acme/abierto"
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.ProjectSettings,
		authz.ProjectChecks, authz.UserRead, authz.UserCommunity)
	if _, err := f.pool.Exec(context.Background(), `UPDATE projects SET archived_at = now() WHERE id = ANY($1)`, []any{f.pub.ID, f.priv.ID}); err != nil {
		t.Fatal(err)
	}

	for _, w := range [][2]string{
		{"PATCH", base},                           // proyecto
		{"POST", base + "/issues"},                // issues
		{"POST", base + "/milestones"},            // hitos
		{"POST", base + "/changes/1/comments"},    // conversación
		{"PUT", base + "/changes/1/labels/watch"}, // una etiqueta llamada como una ruta personal
		{"POST", base + "/labels"},                // etiquetas
		{"POST", base + "/proposals"},             // propuestas
		{"POST", base + "/releases"},              // versiones
		{"POST", base + "/trunks"},                // troncos
		{"POST", base + "/webhooks"},              // webhooks
		{"POST", base + "/changes/1/checks"},      // estados de CI
		{"POST", base + "/discussions/1/vote"},    // discusiones
		{"POST", base + "/issues/1/reactions"},    // reacciones
		{"POST", base + "/releases/v1/reactions"}, // reacciones de una versión
		{"POST", base + "/releases/v1/discussion"},
	} {
		if code, obj, _ := f.send(w[0], w[1], tok, `{}`); code != 403 || errCode(obj) != "project_archived" {
			t.Errorf("%s %s: %d %v", w[0], w[1], code, obj)
		}
	}

	// Leer sigue valiendo.
	if code, obj, _, _ := f.get(base, tok); code != 200 {
		t.Errorf("leer el proyecto: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get(base+"/issues", ""); code != 200 {
		t.Errorf("leer issues sin token: %d %v", code, obj)
	}
	// Lo que es de la persona, también.
	for _, m := range []string{"PUT", "DELETE"} {
		if code, obj, _ := f.send(m, base+"/star", tok, ""); code != 200 {
			t.Errorf("%s star: %d %v", m, code, obj)
		}
	}
	if code, obj, _ := f.send("DELETE", base+"/watch", tok, ""); errCode(obj) == "project_archived" {
		t.Errorf("dejar de observar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", base+"/help-offers", tok, ""); errCode(obj) == "project_archived" {
		t.Errorf("retirar el ofrecimiento propio: %d %v", code, obj)
	}
	// Quien no puede leer el proyecto no se entera de que está archivado.
	ajeno := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/cerrado/issues", ajeno, `{"title":"x"}`); code != 404 {
		t.Errorf("privado y archivado sin acceso: %d %v", code, obj)
	}
}
