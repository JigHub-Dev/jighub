package web

import (
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/codesearch"
	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// ---------- búsqueda global ----------

// GlobalSearchVM es el dato de la búsqueda global.
type GlobalSearchVM struct {
	Page
	Text     string
	Kind     string // todo | proyectos | discusiones | wiki | temas | personas | orgs
	Projects []CardVM
	People   []PersonRef
	Orgs     []PersonRef
	Empty    bool

	Discussions []DiscussionHitVM
	DiscTotal   int
	DiscProblem string // un filtro que no se entiende, o por qué no se pudo buscar
	Saved       SavedSearchesVM
	WikiHits    []WikiHitVM
	WikiTotal   int
	Topics      []community.TopicCount
	Counts      map[string]string // recuento por pestaña; vacío sin texto
	AgentFilter AgentFilterVM     // chip «Ocultar agentes» (agentes_filtro.go); solo afecta a la búsqueda de personas
}

func (s *Server) globalSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, logged := s.currentUser(r)
	up := &u
	if !logged {
		up = nil
	}
	vm := GlobalSearchVM{Text: strings.TrimSpace(r.URL.Query().Get("q")), Kind: r.URL.Query().Get("tipo"), AgentFilter: agentFilterOf(r)}
	switch vm.Kind {
	case "proyectos", "discusiones", "wiki", "temas", "personas", "orgs":
	default:
		vm.Kind = "todo"
	}
	vm.Page = s.liteUser(w, r, up, "inicio", "Buscar", Crumb{Label: "Buscar"})
	textMax := 80
	if f, err := codesearch.ParseDiscussionQuery(vm.Text); err != nil || f.Qualified {
		textMax = orgAllDiscText // con filtros hace falta más sitio
	}
	if len([]rune(vm.Text)) > textMax {
		vm.Text = string([]rune(vm.Text)[:textMax])
	}
	if vm.Text != "" {
		var projTotal int
		vm.Projects, projTotal = s.searchProjects(r, up, vm.Text)
		people, _ := s.com.SearchPeople(ctx, vm.Text, searchPeopleLimit, vm.AgentFilter.On)
		for _, p := range people {
			ref := personRef(p.Handle, p.DisplayName, p.Kind)
			ref.Note = p.Bio
			vm.People = append(vm.People, ref)
		}
		orgs, _ := s.com.SearchOrgs(ctx, vm.Text, searchOrgsLimit)
		for _, o := range orgs {
			vm.Orgs = append(vm.Orgs, PersonRef{Handle: o.Slug, DisplayName: o.Name, Kind: "org", Href: "/" + o.Slug, Note: o.Description})
		}
		s.searchDiscussionsAndTopics(r, up, &vm)
		s.searchWiki(r, up, &vm)
		vm.Counts = map[string]string{
			"proyectos":   itoaC(projTotal),
			"discusiones": itoaC(vm.DiscTotal),
			"wiki":        itoaC(vm.WikiTotal),
			"temas":       capCount(len(vm.Topics), searchTopicsLimit),
			"personas":    capCount(len(vm.People), searchPeopleLimit),
			"orgs":        capCount(len(vm.Orgs), searchOrgsLimit),
		}
		vm.Empty = projTotal+len(vm.People)+len(vm.Orgs)+vm.DiscTotal+vm.WikiTotal+len(vm.Topics) == 0 && vm.DiscProblem == ""
	}
	if vm.Kind == "discusiones" {
		current := vm.Text
		if vm.DiscProblem != "" {
			current = ""
		}
		vm.Saved = s.savedViewsBar(r, up, issues.ViewDiscussions, current)
		if kind, text := s.takeFlash(w, r); text != "" {
			vm.Page.Flash, vm.Page.FlashKind = text, kind
		}
	}
	s.render(w, r, http.StatusOK, globalSearchPage(vm))
}

// searchProjects busca entre los proyectos que quien mira puede leer (no solo los que aparecen en el inicio).
// Devuelve las tarjetas de los primeros resultados y cuántos proyectos coinciden en total.
func (s *Server) searchProjects(r *http.Request, viewer *store.User, text string) ([]CardVM, int) {
	ctx := r.Context()
	ps, _ := s.visibleProjects(ctx, viewer)
	needle := strings.ToLower(text)
	type hit struct {
		id    uuid.UUID
		score int
	}
	var hits []hit
	for _, p := range ps {
		name, desc := strings.ToLower(p.Name), strings.ToLower(p.Description)
		score := 0
		switch {
		case name == needle:
			score = 100
		case strings.HasPrefix(name, needle):
			score = 60
		case strings.Contains(name, needle):
			score = 40
		}
		for _, t := range p.Topics {
			if t == needle {
				score += 30
			}
		}
		if strings.Contains(desc, needle) {
			score += 10
		}
		if score > 0 {
			hits = append(hits, hit{p.ID, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	total := len(hits)
	if len(hits) > 24 {
		hits = hits[:24]
	}
	ids := make([]uuid.UUID, len(hits))
	for i, h := range hits {
		ids[i] = h.id
	}
	cards, _ := s.com.CardsOf(ctx, ids)
	order := map[uuid.UUID]int{}
	for i, id := range ids {
		order[id] = i
	}
	sort.SliceStable(cards, func(i, j int) bool { return order[cards[i].Project.ID] < order[cards[j].Project.ID] })
	return cardVMs(cards), total
}
