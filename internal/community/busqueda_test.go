package community_test

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

// abre abre una discusión como quien mantiene (sin cupos) y le pone el texto largo, si lo hay.
func (e *env) abre(t *testing.T, p store.Project, author store.User, title, body string) store.Discussion {
	t.Helper()
	d, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: p, Author: author, Category: "general", Title: title, IsMaintainer: true})
	if err != nil {
		t.Fatalf("abrir %q: %v", title, err)
	}
	if body != "" {
		e.describe(t, d, body)
	}
	return d
}

func (e *env) describe(t *testing.T, d store.Discussion, body string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := e.pool.QueryRow(e.ctx, `INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
		VALUES ($1, 'discussion', $2, 'description', 'user', 'x', $3) RETURNING id`, d.ProjectID, strconv.Itoa(int(d.Number)), body).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func titulos(hits []community.DiscussionHit) []string {
	out := []string{}
	for _, h := range hits {
		out = append(out, h.Title)
	}
	return out
}

func TestSearchDiscussionsTitleBodyAndVisibility(t *testing.T) {
	e := newEnv(t)
	otro, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	e.abre(t, e.proj, e.beto, "Soportar Windows", "")
	e.abre(t, e.proj, e.ana, "Ideas varias", "En Windows falla el instalador al pedir permisos.")
	oculta := e.abre(t, e.proj, e.ana, "Hilo oculto sobre Windows", "")
	if err := e.q.HideDiscussion(e.ctx, store.HideDiscussionParams{ProjectID: e.proj.ID, Number: oculta.Number}); err != nil {
		t.Fatal(err)
	}
	e.abre(t, e.proj, e.bot, "Windows desde el robot", "")
	secreta := e.abre(t, e.proj, e.ana, "Otro tema", "")
	cid := e.describe(t, secreta, "Windows secreto")
	if _, err := e.pool.Exec(e.ctx, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
		VALUES ($1, 'discussion', $2, 'hidden', $3, 'ana')`, e.proj.ID, strconv.Itoa(int(secreta.Number)), cid); err != nil {
		t.Fatal(err)
	}
	e.abre(t, otro, e.ana, "Windows en otro proyecto", "")

	ids := []uuid.UUID{e.proj.ID}
	hits, total, err := e.svc.SearchDiscussions(e.ctx, ids, nil, "windows", 10)
	if err != nil {
		t.Fatal(err)
	}
	// Primero el título que empieza por el texto, luego el que lo contiene, al final la que solo coincide en el texto.
	// La oculta, la del texto oculto y la de un proyecto que no se pidió no salen ni cuentan.
	want := []string{"Windows desde el robot", "Soportar Windows", "Ideas varias"}
	if !reflect.DeepEqual(titulos(hits), want) || total != 3 {
		t.Fatalf("resultados %v (total %d), quiero %v", titulos(hits), total, want)
	}
	if hits[2].Snippet == "" || hits[0].Snippet != "" || hits[1].Snippet != "" {
		t.Errorf("solo la que coincide en el texto lleva extracto: %q %q %q", hits[0].Snippet, hits[1].Snippet, hits[2].Snippet)
	}
	if hits[2].OrgSlug != "acme" || hits[2].ProjectSlug != "herramientas" || hits[2].Number != 2 || hits[2].Author != "ana" {
		t.Errorf("datos de la discusión: %+v", hits[2])
	}

	// El total cuenta todo aunque el límite recorte.
	hits, total, _ = e.svc.SearchDiscussions(e.ctx, ids, nil, "windows", 1)
	if len(hits) != 1 || total != 3 {
		t.Errorf("con límite 1: %d resultados, total %d", len(hits), total)
	}
	// Quien bloqueó a ana (y por tanto a su agente) no ve sus discusiones, y tampoco las cuenta.
	if err := e.svc.BlockUser(e.ctx, e.beto, e.ana); err != nil {
		t.Fatal(err)
	}
	root := community.Root(e.beto)
	hits, total, _ = e.svc.SearchDiscussions(e.ctx, ids, &root, "windows", 10)
	if !reflect.DeepEqual(titulos(hits), []string{"Soportar Windows"}) || total != 1 {
		t.Errorf("con ana bloqueada: %v (total %d)", titulos(hits), total)
	}
	// Quien no bloqueó a nadie sigue viendo todo.
	rootAna := community.Root(e.ana)
	if _, total, _ = e.svc.SearchDiscussions(e.ctx, ids, &rootAna, "windows", 10); total != 3 {
		t.Errorf("el bloqueo es de quien bloquea: total %d", total)
	}
	// Comodines del texto, texto vacío, sin proyectos.
	if _, total, _ = e.svc.SearchDiscussions(e.ctx, ids, nil, "%", 10); total != 0 {
		t.Error("el % no es comodín")
	}
	if hits, total, _ = e.svc.SearchDiscussions(e.ctx, nil, nil, "windows", 10); len(hits) != 0 || total != 0 {
		t.Error("sin proyectos no hay resultados")
	}
	// Con las discusiones apagadas, no aparecen.
	if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: e.proj.ID, Topics: []string{}, DiscussionsOn: false}); err != nil {
		t.Fatal(err)
	}
	if _, total, _ = e.svc.SearchDiscussions(e.ctx, ids, nil, "windows", 10); total != 0 {
		t.Error("un proyecto con las discusiones apagadas no aporta resultados")
	}
}

func TestSearchTopics(t *testing.T) {
	e := newEnv(t)
	mk := func(slug string, listed bool, topics ...string) {
		p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: p.ID, Description: "d", Topics: topics, Listed: listed, DiscussionsOn: true}); err != nil {
			t.Fatal(err)
		}
	}
	mk("a", true, "go", "golang")
	mk("b", true, "go", "rust")
	mk("c", false, "gopher")
	got, err := e.svc.SearchTopics(e.ctx, "GO", 10)
	if err != nil {
		t.Fatal(err)
	}
	// El tema igual al texto primero; el que no pidió aparecer en Explorar no se cuenta.
	want := []community.TopicCount{{Topic: "go", N: 2}, {Topic: "golang", N: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("temas = %+v, quiero %+v", got, want)
	}
	if got, _ := e.svc.SearchTopics(e.ctx, "%", 10); len(got) != 0 {
		t.Error("el % no es comodín")
	}
	if got, _ := e.svc.SearchTopics(e.ctx, "  ", 10); len(got) != 0 {
		t.Error("sin texto no hay temas")
	}
}
