package community_test

import (
	"testing"
	"time"

	"jighub/internal/store"
)

func TestStreakOfRachaDeVerdeEIncidente(t *testing.T) {
	e := newEnv(t)
	if st, err := e.svc.StreakOf(e.ctx, e.proj.ID); err != nil || st.Known {
		t.Fatalf("sin corridas no hay racha: %+v %v", st, err)
	}
	// verde (hace 10 h), rojo (hace 6 h), verde (hace 4 h) y verde (hace 1 h): la racha de verde empieza hace 4 h.
	e.run(t, e.proj, 10*time.Hour, true, 10)
	e.run(t, e.proj, 6*time.Hour, false, 11)
	e.run(t, e.proj, 4*time.Hour, true, 12)
	e.run(t, e.proj, time.Hour, true, 14)
	st, err := e.svc.StreakOf(e.ctx, e.proj.ID)
	if err != nil || !st.Known || !st.OK || !st.HasOK || st.Tip != 14 {
		t.Fatalf("racha de verde: %+v %v", st, err)
	}
	if d := time.Since(st.Since); d < 3*time.Hour+55*time.Minute || d > 4*time.Hour+5*time.Minute {
		t.Errorf("la racha de verde empieza hace ~4 h, no hace %v", d)
	}
	// Un rojo abre un incidente: la racha pasa a ser de rojo y el último verde sigue siendo @14.
	e.run(t, e.proj, 30*time.Minute, false, 15)
	e.run(t, e.proj, 10*time.Minute, false, 16)
	st, err = e.svc.StreakOf(e.ctx, e.proj.ID)
	if err != nil || st.OK || !st.HasOK || st.Tip != 14 {
		t.Fatalf("incidente abierto: %+v %v", st, err)
	}
	if d := time.Since(st.Since); d < 25*time.Minute || d > 35*time.Minute {
		t.Errorf("el incidente lleva ~30 min abierto, no %v", d)
	}
}

func TestSitemapDataSoloPublicoYListado(t *testing.T) {
	e := newEnv(t)
	mk := func(slug, vis string, listed bool) store.Project {
		p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: vis})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: p.ID, Topics: []string{}, Listed: listed, DiscussionsOn: true}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	pub := mk("abierto", "public", true)
	mk("sin-listar", "public", false)
	mk("reservado", "private", true)
	mk("interno", "internal", true)
	e.land(t, pub, 1, "robot-ana", "ana", "t", 5*time.Hour)
	e.land(t, pub, 2, "robot-ana", "ana", "t", 2*time.Hour)

	sm, err := e.svc.SitemapData(e.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var slugs []string
	for _, p := range sm.Projects {
		slugs = append(slugs, p.Slug)
	}
	// «herramientas» (de newEnv) es público pero no pidió aparecer.
	if len(slugs) != 1 || slugs[0] != "abierto" {
		t.Fatalf("solo entran los públicos y listados: %v", slugs)
	}
	if d := time.Since(sm.Projects[0].LastMod); d < time.Hour+55*time.Minute || d > 2*time.Hour+5*time.Minute {
		t.Errorf("lastmod es el último @N (hace ~2 h): %v", d)
	}
	// Un perfil recién creado y con pocos lands no entra: se envejecen las cuentas.
	if sm0, _ := e.svc.SitemapData(e.ctx); len(sm0.People) != 0 {
		t.Errorf("un perfil nuevo no se indexa: %v", sm0.People)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET created_at = now() - interval '40 days'`); err != nil {
		t.Fatal(err)
	}
	sm, _ = e.svc.SitemapData(e.ctx)
	// ana tiene perfil público y lands (los suyos y los de su agente); beto no tiene lands; el agente es privado hasta que su responsable lo activa.
	var people []string
	for _, p := range sm.People {
		people = append(people, p.Handle)
	}
	if len(people) != 1 || people[0] != "ana" {
		t.Errorf("perfiles del sitemap: %v", people)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET agent_public = true WHERE id = $1`, e.bot.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET profile_hidden = true WHERE id = $1`, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	sm, _ = e.svc.SitemapData(e.ctx)
	people = nil
	for _, p := range sm.People {
		people = append(people, p.Handle)
	}
	if len(people) != 1 || people[0] != "robot-ana" {
		t.Errorf("un perfil oculto no entra y un agente público sí: %v", people)
	}
}
