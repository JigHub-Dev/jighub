package web_test

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Administrar la instalación no mete lo ajeno en las pantallas de uso normal: ni la organización privada de otra cuenta ni
// sus proyectos salen en las listas, los selectores, la búsqueda o el alcance de una máquina. /admin lo sigue viendo todo.
func TestQuienAdministraVeSoloLoSuyo(t *testing.T) {
	e := newDeviceEnv(t)
	e.withOnboarding(t)
	ctx := rls.Maintenance(context.Background(), "prueba: lo ajeno")
	ajena, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "ajenazz", Name: "Ajenazz"})
	if err != nil {
		t.Fatal(err)
	}
	carla := mustUser(t, e.env, "carla")
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: ajena.ID, UserID: carla.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	oculto, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: ajena.ID, Slug: "ocultozz", Name: "ocultozz", JigdProject: "ocultozz", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	ana := mustUser(t, e.env, "ana")
	if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = true WHERE id = $1`, ana.ID); err != nil {
		t.Fatal(err)
	}
	ana.IsInstanceAdmin = true

	nada := func(where, page string) {
		t.Helper()
		for _, s := range []string{"ajenazz", "Ajenazz", "ocultozz"} {
			if i := strings.Index(page, s); i >= 0 {
				t.Errorf("%s nombra lo ajeno: …%s…", where, page[max(0, i-150):min(len(page), i+80)])
				return
			}
		}
	}
	for _, path := range []string{"/", "/proyectos", "/proyectos/conmutador", "/nuevo", "/nuevo?org=ajenazz", "/importar", "/nuevo/plantilla", "/tableros", "/actividad", "/para-mirar", "/paleta", "/orgs", "/issues", "/propuestas", "/preguntas",
		"/ajustes/tokens", "/equipo/jig/derivar"} {
		w := e.get(t, path)
		if w.Code >= 500 {
			t.Errorf("%s: %d", path, w.Code)
		}
		nada(path, body(w))
	}
	// La búsqueda repite lo que se escribió: se mira que no salga el enlace al proyecto.
	for _, path := range []string{"/buscar?q=ocultozz", "/paleta?q=ocultozz"} {
		if page := body(e.get(t, path)); strings.Contains(page, "ajenazz") {
			t.Errorf("%s encuentra lo ajeno", path)
		}
	}
	// Lo suyo sigue ahí.
	expect(t, e.get(t, "/nuevo"), 200, `value="equipo"`)
	expect(t, e.get(t, "/proyectos"), 200, "equipo")

	// Aprobar una máquina: ni se ofrece, ni se puede colar a mano, ni «Todos» lo incluye.
	m := nuevaMaquina(t, "203.0.113.7")
	device, user := e.begin(t, m, "jig")
	nada("aprobar una máquina", body(e.cpost(t, "/dispositivo", url.Values{"user_code": {user}})))
	a := url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"algunos"}, "proyecto": {oculto.ID.String()}}
	expect(t, e.cpost(t, "/dispositivo/aprobar", a), 400, "Solo puedes dar acceso a proyectos")
	a = url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"todo"}}
	expect(t, e.cpost(t, "/dispositivo/aprobar", a), 200, "Máquina conectada")
	got, out := e.poll(t, m, "jig", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	if s, _ := jwtClaims(t, out)["scope"].(string); !strings.Contains(s, "project:jig:land") || strings.Contains(s, "ocultozz") || strings.Contains(s, "secreto") {
		t.Errorf("alcance de la máquina de quien administra: %q", s)
	}

	// Lo que se puede leer no cambió: lo decide todavía el rol de administración; solo dejó de listarse.
	az := authz.New(e.q.(*store.Queries))
	if !az.Can(ctx, authz.ActorOf(ana), authz.ProjectRead, authz.ProjectRes(oculto)) {
		t.Error("quien administra sigue pudiendo abrirlo a propósito")
	}
	all, err := az.ReadableProjects(ctx, authz.ActorOf(ana))
	if err != nil || !hasProject(all, oculto.ID) {
		t.Errorf("ReadableProjects: %v", err)
	}
	// Y /admin lo sigue viendo.
	expect(t, e.get(t, "/admin/organizaciones"), 200, "ajenazz")
}

func hasProject(list []store.Project, id uuid.UUID) bool {
	return slices.ContainsFunc(list, func(p store.Project) bool { return p.ID == id })
}
