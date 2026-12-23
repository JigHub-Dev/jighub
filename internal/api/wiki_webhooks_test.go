package api_test

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/hechos"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Crear, editar, borrar y recuperar una página avisan sin el cuerpo ni el motivo; una edición que no cambia nada, no.
func TestElWebhookRecibeLoQuePasaEnLaWiki(t *testing.T) {
	f := setup(t)
	f.withWiki()
	r := hooked(t, f, f.withTools(t))
	ana := f.writerToken(t, f.ana)

	code, obj, _ := f.send("POST", wikiPub+"/pages", ana, `{"title":"Manual","body":"cuerpo-reservado","note":"motivo-reservado"}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id := obj["id"].(string)
	page := wikiPub + "/pages/manual"
	edit := func(rev any) {
		t.Helper()
		code, o, _ := f.send("PATCH", page, ana, `{"page_id":"`+id+`","base_rev":`+strconv.Itoa(int(rev.(float64)))+`,"body":"otro-reservado"}`)
		if code != 200 {
			t.Fatalf("editar: %d %v", code, o)
		}
		obj = o
	}
	edit(obj["rev"])
	edit(obj["rev"]) // nada cambia
	if code, o, _ := f.send("DELETE", page+"?page_id="+id+"&base_rev="+strconv.Itoa(int(obj["rev"].(float64))), ana, ""); code != 204 {
		t.Fatalf("borrar: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", wikiPub+"/deleted/"+id+"/restore", ana, ""); code != 200 {
		t.Fatalf("recuperar: %d %v", code, o)
	}

	for _, typ := range []string{webhooks.WikiCreated, webhooks.WikiEdited, webhooks.WikiDeleted, webhooks.WikiRestored} {
		got := r.of(typ)
		if len(got) != 1 || got[0].Actor != f.ana.Handle || got[0].Data["page"] != float64(1) {
			t.Fatalf("%s: %v", typ, r.raw)
		}
		title, url := "Manual", "https://hub.example.com/acme/abierto/wiki/manual"
		if typ == webhooks.WikiDeleted {
			title, url = "", "https://hub.example.com/acme/abierto/wiki"
		}
		if s, _ := got[0].Data["title"].(string); s != title || got[0].Data["url"] != url {
			t.Fatalf("%s: %+v", typ, got[0].Data)
		}
	}
	for _, body := range r.raw {
		if strings.Contains(body, "reservado") {
			t.Fatalf("salió texto de la página: %s", body)
		}
	}
}

// De una página oculta no sale nada, tampoco cuando la toca quien modera.
func TestElWebhookNoSeEnteraDeUnaPaginaOculta(t *testing.T) {
	f := setup(t)
	f.withWiki()
	f.maintains(t, f.ana, f.pub)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings)
	code, obj, _ := f.send("POST", wikiPub+"/pages", ana, `{"title":"Escondida","body":"texto"}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	f.exec(t, `INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, by_name)
		SELECT c.project_id, c.subject_kind, c.subject_key, 'hidden', c.id, 'ana' FROM conv_comments c
		JOIN wiki_pages w ON w.comment_id = c.id WHERE w.slug = 'escondida'`)
	r := hooked(t, f, f.withTools(t))
	id := obj["id"].(string)
	code, obj, _ = f.send("PATCH", wikiPub+"/pages/escondida", ana, `{"page_id":"`+id+`","base_rev":`+strconv.Itoa(int(obj["rev"].(float64)))+`,"body":"otro"}`)
	if code != 200 {
		t.Fatalf("editar: %d %v", code, obj)
	}
	if code, o, _ := f.send("DELETE", wikiPub+"/pages/escondida?page_id="+id+"&base_rev="+strconv.Itoa(int(obj["rev"].(float64))), ana, ""); code != 204 {
		t.Fatalf("borrar: %d %v", code, o)
	}
	if len(r.raw) != 0 {
		t.Fatalf("una página oculta avisó: %v", r.raw)
	}
}

// El original solo se entera de una copia que cualquiera puede leer: de una privada o interna no sale nada.
func TestElOriginalNoSeEnteraDeUnaCopiaQueNoEsPublica(t *testing.T) {
	f := setup(t)
	r := hooked(t, f, f.withTools(t))
	com := community.New(f.pool, f.q)
	ctx := context.Background()
	adopt := func(slug, visibility string) {
		t.Helper()
		made, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		if err := com.AdoptOrigin(ctx, made, f.pub, 1); err != nil {
			t.Fatal(err)
		}
	}
	adopt("copia-reservada", authz.VisPrivate)
	adopt("copia-de-casa", authz.VisInternal)
	if len(r.raw) != 0 {
		t.Fatalf("una copia que no es pública avisó: %v", r.raw)
	}
	adopt("copia-abierta", authz.VisPublic)
	got := r.of(webhooks.ProjectDerived)
	if len(r.raw) != 1 || len(got) != 1 || got[0].Project.Slug != "abierto" || got[0].Data["derived_project"] != "acme/copia-abierta" {
		t.Fatalf("%v", r.raw)
	}
}

// Publicar la copia avisa al original, una sola vez aunque se cierre y se vuelva a abrir.
func TestPublicarLaCopiaAvisaAlOriginalUnaVez(t *testing.T) {
	f := setup(t)
	r := hooked(t, f, f.withTools(t))
	ctx := context.Background()
	made, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: "copia", Name: "copia", JigdProject: "copia", Visibility: authz.VisPrivate})
	if err != nil {
		t.Fatal(err)
	}
	if err := community.New(f.pool, f.q).AdoptOrigin(ctx, made, f.pub, 1); err != nil {
		t.Fatal(err)
	}
	set := func(from, to string) {
		t.Helper()
		f.exec(t, `UPDATE projects SET visibility = $1 WHERE id = $2`, to, made.ID)
		hechos.Anotar(ctx, f.q, made, hechos.Visibility, authz.ActorOf(f.ana), map[string]any{"from": from, "to": to})
	}
	if got := r.of(webhooks.ProjectDerived); len(got) != 0 {
		t.Fatalf("privada: %v", r.raw)
	}
	set(authz.VisPrivate, authz.VisPublic)
	set(authz.VisPublic, authz.VisPrivate)
	set(authz.VisPrivate, authz.VisPublic)
	got := r.of(webhooks.ProjectDerived)
	if len(got) != 1 || got[0].Project.Slug != "abierto" || got[0].Data["derived_project"] != "acme/copia" {
		t.Fatalf("%v", r.raw)
	}
}

// jigCopia contesta que la copia se hizo.
type jigCopia struct{ jigSinCopias }

func (jigCopia) CopyProject(_ context.Context, in jigd.CopyInput) (jigd.Copied, error) {
	return jigd.Copied{Origin: jigd.CopyOrigin{Project: in.Project, CutTx: 1}}, nil
}

// Derivar crea la copia privada: el webhook del original no recibe nada.
func TestDerivarNoAvisaAlOriginalPorUnaCopiaPrivada(t *testing.T) {
	f := setup(t)
	wh := f.withTools(t)
	r := hooked(t, f, wh)
	f.a.SetCommunity(api.CommunityTools{Com: community.New(f.pool, f.q)})
	f.a.SetForks(api.ForkTools{Jig: jigCopia{jigSinCopias{t}}, Props: &proposals.Service{}})
	if err := f.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectCreate)
	if code, o, _ := f.send("POST", "/api/v1/projects/acme/abierto/forks", ana, `{"slug":"copia-reservada"}`); code != 201 {
		t.Fatalf("derivar: %d %v", code, o)
	}
	if got := r.of(webhooks.ProjectDerived); len(got) != 0 {
		t.Fatalf("una copia privada avisó al original: %v", r.raw)
	}
}
