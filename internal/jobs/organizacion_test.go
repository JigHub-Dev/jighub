package jobs

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
)

// D102 contra un jigd de verdad: con la capacidad, cada proyecto queda dicho a jig y apuntado; sin ella (un jig anterior) no se
// envía ni se apunta nada. Se prueba con los dos cambiando JIGHUB_E2E_JIGD.
func TestRepasoDeOrganizaciones(t *testing.T) {
	const issuer = "https://jighub.e2e.test"
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	server := jigdtest.Start(t)
	server.Import("con-jig", map[string]string{"a.txt": "a\n"})
	server.Import("en-duda", map[string]string{"a.txt": "a\n"})
	authz.RestrictCode(q) // como con JIGHUB_PROJECT_CREATION=admin: sin decir que es tarea de jighub, nada sale hacia jig
	t.Cleanup(func() { authz.RestrictCode(nil) })

	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]uuid.UUID{}
	for _, name := range []string{"en-duda", "sin-jig", "con-jig"} { // los que no se pueden decir van antes: no frenan al sano
		p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: name, Name: name, JigdProject: name, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = p.ID
	}

	if _, err := pool.Exec(ctx, "UPDATE projects SET jigd_doubt_ms = 1 WHERE id = $1", ids["en-duda"]); err != nil {
		t.Fatal(err)
	}

	var ping struct{ Capabilities []string }
	if err := json.Unmarshal(server.Call("ping", nil), &ping); err != nil {
		t.Fatal(err)
	}
	supported := slices.Contains(ping.Capabilities, jigd.CapProjectOrg)
	t.Logf("jigd sabe project_org: %v", supported)

	w := &projectOrgsWorker{q: q, jd: jigd.New(server.Socket), issuer: issuer}
	told := func(name string) string {
		p, err := q.GetProjectByID(ctx, ids[name])
		if err != nil {
			t.Fatal(err)
		}
		if p.JigOrg == nil {
			return ""
		}
		return *p.JigOrg
	}
	inJig := func() string {
		var out struct{ Issuer, Organization string }
		if err := json.Unmarshal(server.Call("project_org", map[string]any{"project": "con-jig"}), &out); err != nil {
			t.Fatal(err)
		}
		return out.Issuer + " " + out.Organization
	}
	run := func(want string) {
		t.Helper()
		job, err := jobContext(ctx, q, ProjectOrgsArgs{}.Kind(), []byte("{}")) // con el que lo corre la cola
		if err != nil {
			t.Fatal(err)
		}
		if err := w.Work(job, nil); err != nil {
			t.Fatal(err)
		}
		if !supported {
			want = ""
		}
		if got := told("con-jig"); got != want {
			t.Errorf("apuntado %q, se esperaba %q", got, want)
		}
		if got := told("sin-jig"); got != "" {
			t.Errorf("se apuntó un proyecto que jig no tiene: %q", got)
		}
		if got := told("en-duda"); got != "" {
			t.Errorf("se le dijo a jig un proyecto en duda: %q", got)
		}
		if supported && inJig() != want {
			t.Errorf("jig dice %q, se esperaba %q", inJig(), want)
		}
	}

	want := issuer + " org:org:" + org.ID.String()
	run(want)
	run(want) // repetir no cambia nada

	// El mismo nombre registrado después en otra organización no le quita el proyecto a la primera.
	late, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "tarde", Name: "Tarde"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: late.ID, Slug: "copia", Name: "copia", JigdProject: "con-jig", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	run(want)

	// Cambiar de organización (una transferencia) lo deja pendiente otra vez, sin avisar a nadie.
	other, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE projects SET org_id = $2 WHERE id = $1", ids["con-jig"], other.ID); err != nil {
		t.Fatal(err)
	}
	run(issuer + " org:org:" + other.ID.String())

	// En un espacio personal el proyecto es de la persona, como sus máquinas.
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgOrigin(ctx, store.AddOrgOriginParams{OrganizationID: other.ID, CreatedBy: ana.ID, Personal: true}); err != nil {
		t.Fatal(err)
	}
	run(issuer + " person:user:" + ana.ID.String())
}
