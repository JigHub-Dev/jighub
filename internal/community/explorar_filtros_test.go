package community_test

import (
	"reflect"
	"sort"
	"testing"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
)

// slugsDe devuelve los slugs de una consulta de Explorar, ordenados.
func slugsDe(t *testing.T, e *env, q community.ExploreQuery) []string {
	t.Helper()
	cards, total, err := e.svc.Explore(e.ctx, q)
	if err != nil {
		t.Fatalf("Explore(%+v): %v", q, err)
	}
	if total != len(cards) {
		t.Fatalf("Explore(%+v): total=%d pero devolvió %d tarjetas", q, total, len(cards))
	}
	out := []string{}
	for _, c := range cards {
		out = append(out, c.Project.Slug)
	}
	sort.Strings(out)
	return out
}

func TestExploreFiltersByFacetsGreenAndAgents(t *testing.T) {
	e := newEnv(t)
	mk := func(slug string, listed bool, topics ...string) store.Project {
		p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		if topics == nil {
			topics = []string{}
		}
		if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: p.ID, Description: "d " + slug, Topics: topics, Listed: listed, DiscussionsOn: true}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	facets := func(p store.Project, license string, langs ...string) {
		if err := e.q.UpsertProjectFacets(e.ctx, store.UpsertProjectFacetsParams{ProjectID: p.ID, Tip: 1, Languages: langs, License: license}); err != nil {
			t.Fatal(err)
		}
	}
	vivo := mk("vivo", true, "cli")    // Go + TypeScript, MIT, en verde, con un agente hoy
	oxido := mk("oxido", true, "cli")  // Rust, licencia cambiada, en rojo, sin lands de hoy
	liso := mk("liso", true)           // Go, sin licencia, sin corridas ni lands
	pendiente := mk("pendiente", true) // sin facetas calculadas
	privado := mk("reservado", false)  // Go + MIT pero no pidió aparecer
	facets(vivo, "MIT", "Go", "TypeScript")
	facets(oxido, community.LicenseOther, "Rust")
	facets(liso, "", "Go")
	facets(privado, "MIT", "Go")
	_ = pendiente

	e.land(t, vivo, 1, "robot-a", "ana", "t", time.Hour)
	e.run(t, vivo, 2*time.Hour, false, 1)
	e.run(t, vivo, time.Hour, true, 1) // la última corrida es la que vale
	e.land(t, oxido, 1, "robot-b", "ana", "t", 72*time.Hour)
	e.run(t, oxido, 3*time.Hour, true, 1)
	e.run(t, oxido, time.Hour, false, 1)

	cases := []struct {
		name string
		q    community.ExploreQuery
		want []string
	}{
		{"sin filtros: solo los listados", community.ExploreQuery{}, []string{"liso", "oxido", "pendiente", "vivo"}},
		{"lenguaje Go", community.ExploreQuery{Language: "Go"}, []string{"liso", "vivo"}},
		{"lenguaje secundario", community.ExploreQuery{Language: "TypeScript"}, []string{"vivo"}},
		{"lenguaje que nadie usa", community.ExploreQuery{Language: "Zig"}, []string{}},
		{"licencia MIT", community.ExploreQuery{License: "MIT"}, []string{"vivo"}},
		{"licencia otra", community.ExploreQuery{License: community.LicenseOther}, []string{"oxido"}},
		{"sin licencia calculada y vacía", community.ExploreQuery{License: community.LicenseNone}, []string{"liso"}},
		{"solo en verde: la última corrida", community.ExploreQuery{GreenOnly: true}, []string{"vivo"}},
		{"con agentes hoy", community.ExploreQuery{Agents: community.AgentsWith}, []string{"vivo"}},
		{"sin agentes hoy", community.ExploreQuery{Agents: community.AgentsWithout}, []string{"liso", "oxido", "pendiente"}},
		{"Go y sin agentes", community.ExploreQuery{Language: "Go", Agents: community.AgentsWithout}, []string{"liso"}},
		{"Go, MIT, verde y con agentes", community.ExploreQuery{Language: "Go", License: "MIT", GreenOnly: true, Agents: community.AgentsWith}, []string{"vivo"}},
		{"con tema", community.ExploreQuery{Topic: "cli", Language: "Rust"}, []string{"oxido"}},
		{"con texto", community.ExploreQuery{Text: "vivo", Language: "Go"}, []string{"vivo"}},
		{"incompatibles", community.ExploreQuery{Language: "Rust", GreenOnly: true}, []string{}},
	}
	for _, c := range cases {
		if got := slugsDe(t, e, c.q); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, quiero %v", c.name, got, c.want)
		}
	}

	// La paginación cuenta lo filtrado, no el catálogo.
	cards, total, err := e.svc.Explore(e.ctx, community.ExploreQuery{Language: "Go", Limit: 1})
	if err != nil || total != 2 || len(cards) != 1 {
		t.Fatalf("página de un filtrado: total=%d tarjetas=%d err=%v", total, len(cards), err)
	}
}

func TestFacetOptionsCountListedProjects(t *testing.T) {
	e := newEnv(t)
	mk := func(slug string, listed bool, topic string, license string, langs ...string) {
		p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.q.SetProjectPresentation(e.ctx, store.SetProjectPresentationParams{ID: p.ID, Description: "d", Topics: []string{topic}, Listed: listed, DiscussionsOn: true}); err != nil {
			t.Fatal(err)
		}
		if err := e.q.UpsertProjectFacets(e.ctx, store.UpsertProjectFacetsParams{ProjectID: p.ID, Tip: 1, Languages: langs, License: license}); err != nil {
			t.Fatal(err)
		}
	}
	mk("a", true, "uno", "MIT", "Go", "TypeScript")
	mk("b", true, "uno", "MIT", "Go")
	mk("c", true, "dos", "", "Rust")
	mk("d", false, "uno", "Apache-2.0", "Go") // no listado: no cuenta

	all, err := e.svc.FacetOptions(e.ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	wantLangs := []community.FacetOption{{Value: "Go", N: 2}, {Value: "Rust", N: 1}, {Value: "TypeScript", N: 1}}
	wantLic := []community.FacetOption{{Value: "MIT", N: 2}, {Value: community.LicenseNone, N: 1}}
	if !reflect.DeepEqual(all.Languages, wantLangs) || !reflect.DeepEqual(all.Licenses, wantLic) {
		t.Fatalf("opciones = %+v", all)
	}
	uno, err := e.svc.FacetOptions(e.ctx, "uno")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(uno.Languages, []community.FacetOption{{Value: "Go", N: 2}, {Value: "TypeScript", N: 1}}) {
		t.Fatalf("opciones del tema uno = %+v", uno)
	}
}
