package rls_test

import (
	"context"
	"sort"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/codesearch"
	"jighub/internal/dbtest"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// La búsqueda de texto reparte la preselección de un árbol grande en varias consultas a la vez, cada una en su conexión. Aquí los
// tres proyectos repiten los mismos hashes: si una de esas consultas saliera sin el contexto de quien busca o sin el filtro por
// proyecto, aparecerían líneas ajenas o faltarían las propias.
func TestBusquedaDeCodigoRepartidaNoCruzaProyectosNiOrganizaciones(t *testing.T) {
	admin := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(admin)
	org := func(slug string) uuid.UUID {
		o, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		return o.ID
	}
	orgA, orgB := org("aaa"), org("bbb")
	const archivos = 3500 // más de tres tandas
	var files []codesearch.File
	for n := 1; n <= archivos; n++ {
		files = append(files, codesearch.File{Path: "f/" + strconv.Itoa(n), Hash: "h" + strconv.Itoa(n)})
	}
	proyecto := func(owner uuid.UUID, slug, visibility string) store.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: owner, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		// La aguja está en el primero, en uno del medio y en el último: cae en tandas distintas.
		if _, err := admin.Exec(ctx, `INSERT INTO code_file (project_id, hash, content, size)
			SELECT $1, 'h' || n, CASE WHEN n IN (1, 1800, $3) THEN 'la Aguja de ' || $2::text ELSE 'paja de ' || $2::text END, 20
			FROM generate_series(1, $3::int) n`, p.ID, slug, archivos); err != nil {
			t.Fatal(err)
		}
		return p
	}
	publico := proyecto(orgA, "publico", "public")
	privado := proyecto(orgA, "privado", "private")
	ajeno := proyecto(orgB, "ajeno", "public")

	app := dbtest.CloudPool(t, admin)
	buscar := func(c context.Context, p store.Project, o codesearch.Options) []string {
		t.Helper()
		m, err := codesearch.Compile(o)
		if err != nil {
			t.Fatal(err)
		}
		res, err := codesearch.Search(c, app, codesearch.Request{Project: p.ID, Files: files, Matcher: m})
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, f := range res.Files {
			out = append(out, f.Path+" "+f.Found.Blocks[0][0].Text)
		}
		sort.Strings(out)
		return out
	}
	inA, inB := rls.WithOrg(ctx, orgA), rls.WithOrg(ctx, orgB)
	for _, c := range []struct {
		ctx context.Context
		p   store.Project
	}{{inA, publico}, {inA, privado}, {inB, ajeno}} {
		for _, o := range []codesearch.Options{{Pattern: "aguja de"}, {Pattern: "Aguja de", CaseSensitive: true}, {Pattern: `ag.ja\s+de`, Regex: true}} {
			got := buscar(c.ctx, c.p, o)
			if len(got) != 3 {
				t.Fatalf("%s %q: %v", c.p.Slug, o.Pattern, got)
			}
			for _, line := range got {
				if want := "la Aguja de " + c.p.Slug; line[len(line)-len(want):] != want {
					t.Errorf("%s ve una línea ajena: %q", c.p.Slug, line)
				}
			}
		}
	}
	for name, c := range map[string]context.Context{"otra organización": inB, "sin contexto": ctx} {
		for _, p := range []store.Project{publico, privado} {
			if got := buscar(c, p, codesearch.Options{Pattern: "aguja"}); len(got) != 0 {
				t.Errorf("%s ve %s: %v", name, p.Slug, got)
			}
		}
	}
}
