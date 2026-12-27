package fuentes

import (
	"context"
	"slices"
	"strconv"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

func TestCambiosCuyosEnlacesSeMiran(t *testing.T) {
	keys, txs := foundTxs([]Fuente{{Clase: Cambio, Ref: "@7"}, {Clase: Issue, Ref: "#3"}, {Clase: Cambio, Ref: "@7"},
		{Clase: Intentado, Ref: "@9"}, {Clase: Cambio, Ref: "@12"}})
	if !slices.Equal(txs, []int64{7, 12}) || !slices.Equal(keys, []string{"7", "12"}) {
		t.Fatalf("%v %v", keys, txs)
	}
}

// Con base. Quien no lee el otro proyecto, lo apagado y lo oculto: ni sale ni se cuenta.
func TestConversacionesYWikiSoloLoQueSeLee(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	project := func(slug, visibility string) store.Project {
		p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p, secret := project("abierto", "public"), project("secreto", "private")
	p.DiscussionsOn = true
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	link := "mira /equipo/abierto/archivo/a.go#L1"
	for _, x := range []struct {
		p store.Project
		n int
	}{{p, 1}, {p, 2}, {secret, 3}} {
		exec(`INSERT INTO issues (project_id, number, title, author_kind, author_name) VALUES ($1, $2, 'un issue', 'user', 'ana')`, x.p.ID, x.n)
		exec(`INSERT INTO conv_links (project_id, subject_kind, subject_key, rel, target_project_id, target_kind, target_key, created_by)
			VALUES ($1, 'issue', $2::text, 'relates', $3, 'land', '1', 'ana')`, x.p.ID, strconv.Itoa(x.n), p.ID)
	}
	// El #1 cita la línea en su descripción; el #2, en un comentario oculto.
	exec(`INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
		VALUES ($1, 'issue', '1', 'description', 'user', 'ana', $2)`, p.ID, link)
	exec(`WITH c AS (INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
		VALUES ($1, 'issue', '2', 'user', 'ana', $2) RETURNING id)
		INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name) SELECT $1, 'issue', '2', 'hidden', id, 'ana' FROM c`, p.ID, link)

	s := &Service{Q: q, DB: pool}
	c := Consulta{Project: p, Org: "equipo", Slug: "abierto", Viewer: authz.Anonymous(), Objetivo: Objetivo{Path: "a.go"}}
	found := []Fuente{{Clase: Cambio, Ref: "@1"}}
	refs := func(list []Fuente) (out []string) {
		for _, f := range list {
			out = append(out, f.Relacion.String()+" "+f.Ref)
		}
		slices.Sort(out)
		return out
	}
	got, err := s.conversations().Buscar(ctx, c, found)
	if want := []string{"cites_lines #1", "linked #1", "linked #2"}; err != nil || !slices.Equal(refs(got), want) {
		t.Fatalf("anónimo: %v %v", refs(got), err)
	}
	// Preguntando por unas líneas, lo enlazado sale solo de los cambios que pasaron por ellas.
	lines := c
	lines.Objetivo.From, lines.Objetivo.To = 9, 9
	for passed, want := range map[bool]int{false: 0, true: 2} {
		got, _, err := s.linked(ctx, lines, []Fuente{{Clase: Cambio, Ref: "@1", Tramo: passed}})
		if err != nil || len(got) != want {
			t.Fatalf("enlazado con unas líneas (%v): %v %v", passed, refs(got), err)
		}
	}
	c.Project.IssuesOff = true
	if got, err = s.conversations().Buscar(ctx, c, found); err != nil || len(got) != 0 {
		t.Fatalf("issues apagados: %v %v", refs(got), err)
	}

	exec(`WITH c AS (INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_name, body)
		VALUES ($1, 'wiki', '1', 'user', 'ana', 'sobre a.go') RETURNING id),
		w AS (INSERT INTO wiki_pages (project_id, number, slug, title, comment_id, rev) SELECT $1, 1, 'notas', 'Notas', id, 1 FROM c RETURNING id)
		INSERT INTO wiki_revisions (page_id, project_id, rev, title, slug, author_kind, author_name) SELECT id, $1, 1, 'Notas', 'notas', 'user', 'ana' FROM w`, p.ID)
	if got, err = s.documents().Buscar(ctx, c, nil); err != nil || len(got) != 1 || got[0].Texto != "sobre a.go" {
		t.Fatalf("wiki: %+v %v", got, err)
	}
	c.Project.WikiOff = true
	if got, err = s.documents().Buscar(ctx, c, nil); err != nil || len(got) != 0 {
		t.Fatalf("wiki apagada: %v %v", refs(got), err)
	}
}
