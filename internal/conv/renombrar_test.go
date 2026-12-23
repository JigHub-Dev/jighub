package conv_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Lo escrito con los nombres de antes (persona, equipo, organización, proyecto) sigue avisando y enlazando.
func TestRenombrarLoEscritoConNombresDeAntesSigueAvisandoYEnlazando(t *testing.T) {
	e := setup(t)
	bg := context.Background()
	ctx := conv.WithReadable(bg, readsAll)
	cata, err := e.q.CreateUser(bg, store.CreateUserParams{Handle: "cata", DisplayName: "Cata"})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []uuid.UUID{e.ana.ID, e.beto.ID, cata.ID} {
		if err := e.q.AddOrgMember(bg, store.AddOrgMemberParams{OrgID: e.proj.OrgID, UserID: u, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
	}
	team, err := e.q.CreateTeam(bg, store.CreateTeamParams{OrgID: e.proj.OrgID, Slug: "nucleo", Name: "Núcleo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddTeamMember(bg, store.AddTeamMemberParams{TeamID: team.ID, OrgID: e.proj.OrgID, UserID: cata.ID}); err != nil {
		t.Fatal(err)
	}
	other, err := e.q.ProjectBySlug(bg, store.ProjectBySlugParams{OrgID: e.proj.OrgID, Slug: "acuario"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := e.q.RenameUserHandle(bg, store.RenameUserHandleParams{NewHandle: "alberto", ID: e.beto.ID}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddRenamedName(bg, store.AddRenamedNameParams{Kind: "user", Slug: "beto", Subject: e.beto.ID, RenamedBy: &e.beto.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.RenameOrgSlug(bg, store.RenameOrgSlugParams{NewSlug: "cuadrilla", ID: e.proj.OrgID}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddRenamedName(bg, store.AddRenamedNameParams{Kind: "org", Slug: "equipo", Subject: e.proj.OrgID, RenamedBy: &e.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.RenameProjectSlug(bg, store.RenameProjectSlugParams{NewSlug: "pecera", ID: other.ID, OrgID: e.proj.OrgID}); err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddRenameRedirect(bg, store.AddRenameRedirectParams{OrgID: e.proj.OrgID, Slug: "acuario", ProjectID: &other.ID}); err != nil {
		t.Fatal(err)
	}

	proj := e.proj
	proj.OrgSlug = "cuadrilla"
	sub := conv.Subject{Project: proj, Kind: "land", Key: "3"}
	if _, err := e.svc.AddComment(ctx, sub, conv.User(e.ana.ID, "ana"), conv.CommentInput{Body: "@beto, @equipo/nucleo: mirad equipo/acuario@2"}); err != nil {
		t.Fatal(err)
	}
	for who, id := range map[string]uuid.UUID{"la persona": e.beto.ID, "el equipo": cata.ID} {
		notes, err := e.q.ListNoticesForUser(bg, store.ListNoticesForUserParams{RecipientUserID: &id, Limit: 10})
		if err != nil || len(notes) != 1 || notes[0].Kind != "mention" {
			t.Errorf("%s nombrada como antes: %+v %v", who, notes, err)
		}
	}
	got, err := e.svc.Load(ctx, sub, conv.Viewer{UserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	html := got.Entries[len(got.Entries)-1].Thread.Root.HTML
	for _, want := range []string{`href="/cuadrilla/pecera/cambio/2"`, `href="/u/alberto"`} {
		if !strings.Contains(html, want) {
			t.Errorf("falta %q en %s", want, html)
		}
	}
}
