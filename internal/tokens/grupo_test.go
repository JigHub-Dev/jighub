package tokens_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/tokens"
)

// jig da a un runner los trabajos de un proyecto cuando el `group` de su token es, byte a byte, el que se le dijo al proyecto.
// Aquí se comparan los dos: la reclamación que sale en el token, lo que arma tokens.JigGroup (lo que manda `project_group`) y lo
// que arma la consulta que decide a qué proyectos todavía no se les ha dicho.
func TestElGrupoDelTokenEsElDelProyecto(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()

	space, err := x.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "de-ana", Name: "De Ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := x.q.AddOrgOrigin(ctx, store.AddOrgOriginParams{OrganizationID: space.ID, CreatedBy: x.person.ID, Personal: true}); err != nil {
		t.Fatal(err)
	}
	own, err := x.q.CreateProject(ctx, store.CreateProjectParams{OrgID: space.ID, Slug: "propio", Name: "Propio", JigdProject: "propio", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}

	for name, c := range map[string]struct {
		org     uuid.UUID
		project store.Project
		group   string
	}{
		"organización":     {x.org.ID, x.priv, issuer + " org:org:" + x.org.ID.String()},
		"espacio personal": {space.ID, own, issuer + " person:user:" + x.person.ID.String()},
	} {
		runner, err := x.q.CreateRunner(ctx, store.CreateRunnerParams{OrgID: c.org, OwnerUserID: x.person.ID, Name: "mini " + name, Jkt: "jkt " + name, PublicJwk: []byte("{}")})
		if err != nil {
			t.Fatal(err)
		}
		raw, claims, err := x.ex.RunnerToken(ctx, runner, "jig-runner", aud, []string{"project:" + c.project.JigdProject + ":run"})
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.Split(raw, ".")
		if len(parts) != 3 {
			t.Fatalf("%s: no es un JWT", name)
		}
		body, err := b64.DecodeString(parts[1])
		if err != nil {
			t.Fatal(err)
		}
		var sent struct{ Group string }
		if err := json.Unmarshal(body, &sent); err != nil {
			t.Fatal(err)
		}
		responsible, err := tokens.OrgResponsible(ctx, x.q, c.org)
		if err != nil {
			t.Fatal(err)
		}
		if sent.Group != c.group || claims.Group != c.group || tokens.JigGroup(issuer, responsible) != c.group {
			t.Errorf("%s: token %q, project_group %q, se esperaba %q", name, sent.Group, tokens.JigGroup(issuer, responsible), c.group)
		}

		pending := func() bool {
			l, err := x.q.ListProjectsWithoutJigOrg(ctx, issuer)
			if err != nil {
				t.Fatal(err)
			}
			return slices.ContainsFunc(l, func(p store.Project) bool { return p.ID == c.project.ID })
		}
		if !pending() {
			t.Errorf("%s: el proyecto debía estar pendiente de decirse", name)
		}
		if err := x.q.SetProjectJigOrg(ctx, store.SetProjectJigOrgParams{ID: c.project.ID, JigOrg: &sent.Group}); err != nil {
			t.Fatal(err)
		}
		if pending() {
			t.Errorf("%s: la consulta arma otro grupo que el del token (%q)", name, sent.Group)
		}
	}
}
