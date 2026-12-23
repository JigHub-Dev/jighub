package community_test

import (
	"testing"

	"jighub/internal/store"
)

// Tres proyectos de una organización pesan menos que un tema compartido por dos.
func TestTemasPorOrganizacionesDistintas(t *testing.T) {
	e := newEnv(t)
	otra, err := e.q.CreateOrg(e.ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(org store.Organization, slug, topic string) {
		p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: org.Slug + "-" + slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: p.ID, Topics: []string{topic}, Listed: true, DiscussionsOn: true}); err != nil {
			t.Fatal(err)
		}
	}
	mk(e.org, "uno", "repetido")
	mk(e.org, "dos", "repetido")
	mk(e.org, "tres", "repetido")
	mk(e.org, "cuatro", "compartido")
	mk(otra, "cinco", "compartido")
	got, err := e.svc.TopicDirectory(e.ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Topic != "compartido" || got[0].Organizations != 2 || got[1].Projects != 3 || got[0].Moving != 0 {
		t.Fatalf("temas: %+v", got)
	}
}
