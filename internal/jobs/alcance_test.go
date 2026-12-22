package jobs

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func TestCadaTrabajoDeclaraSuAlcance(t *testing.T) {
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	kind := regexp.MustCompile(`\) Kind\(\) string \{ return "([a-z_]+)" \}`)
	var kinds []string
	for _, f := range files {
		src, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range kind.FindAllStringSubmatch(string(src), -1) {
			kinds = append(kinds, m[1])
		}
	}
	if len(kinds) != len(jobScopes) {
		t.Errorf("hay %d tipos de trabajo y %d alcances declarados", len(kinds), len(jobScopes))
	}
	for _, k := range kinds {
		s, ok := jobScopes[k]
		if !ok || (s.cross == "") == (s.orgOf == nil) {
			t.Errorf("%s: declara en alcance.go la organización de su dato o por qué cruza organizaciones", k)
		}
	}
}

// Con un pool como el del modo cloud: un trabajo con dato solo ve su organización aunque la cola parta de mantenimiento, uno
// transversal ve todas y uno sin declarar, ninguna.
func TestAlcanceDeLosTrabajosConRLS(t *testing.T) {
	ctx := context.Background()
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	aq, q := store.New(admin), store.New(app)

	projects := map[string]store.Project{}
	for _, slug := range []string{"acme", "bravo"} {
		org, err := aq.UpsertOrg(ctx, store.UpsertOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		p, err := aq.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: slug + ".app", Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		projects[slug] = p
	}
	queue := rls.Maintenance(ctx, "prueba: la cola")
	visible := func(kind string, args any) []uuid.UUID {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		jctx, err := jobContext(queue, q, kind, raw)
		if err != nil {
			t.Fatal(err)
		}
		list, err := q.ListAllProjects(jctx)
		if err != nil {
			t.Fatal(err)
		}
		var ids []uuid.UUID
		for _, p := range list {
			ids = append(ids, p.ID)
		}
		return ids
	}
	acme, bravo := projects["acme"].ID, projects["bravo"].ID
	var push uuid.UUID
	if err := admin.QueryRow(ctx, `INSERT INTO project_push_mirrors (org_id, project_id, url, branch) VALUES ($1, $2, 'https://git.example.com/a.git', 'main') RETURNING id`,
		projects["acme"].OrgID, acme).Scan(&push); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		kind string
		args any
		want []uuid.UUID
	}{
		{"índice del tronco", "refresh_trunk_index", RefreshTrunkArgs{ProjectID: acme}, []uuid.UUID{acme}},
		{"autoría", "blame_file", BlameFileArgs{ProjectID: bravo}, []uuid.UUID{bravo}},
		{"refresco de todos", "refresh_all_trunks", RefreshAllArgs{}, []uuid.UUID{acme, bravo}},
		{"envío a git", "push_mirror", PushMirrorArgs{MirrorID: push}, []uuid.UUID{acme}},
		{"reloj de los envíos", "push_mirror_tick", PushTickArgs{}, []uuid.UUID{acme, bravo}},
		{"sin declarar", "trabajo_nuevo", struct{}{}, nil},
		{"dato borrado", "refresh_trunk_index", RefreshTrunkArgs{ProjectID: uuid.New()}, nil},
	} {
		got := visible(c.kind, c.args)
		if len(got) != len(c.want) || slices.ContainsFunc(c.want, func(id uuid.UUID) bool { return !slices.Contains(got, id) }) {
			t.Errorf("%s: ve %v, quería %v", c.name, got, c.want)
		}
	}
}
