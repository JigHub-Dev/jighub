package web

import (
	"context"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/codesearch"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// ---------- búsqueda global ----------

func (s *Server) globalSearch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u, logged := s.currentUser(r)
	up := &u
	if !logged {
		up = nil
	}
	vm := vcomunidad.GlobalSearchVM{Text: strings.TrimSpace(r.URL.Query().Get("q")), Kind: r.URL.Query().Get("tipo"), AgentFilter: agentFilterOf(r)}
	switch vm.Kind {
	case "proyectos", "discusiones", "wiki", "temas", "personas", "orgs":
	default:
		vm.Kind = "todo"
	}
	vm.Page = s.liteUser(w, r, up, "inicio", textos.ComunBuscar.T(ctx), vbase.Crumb{Label: textos.ComunBuscar.T(ctx)})
	textMax := 80
	if f, err := codesearch.ParseDiscussionQuery(vm.Text); err != nil || f.Qualified {
		textMax = orgAllDiscText // con filtros hace falta más sitio
	}
	if len([]rune(vm.Text)) > textMax {
		vm.Text = string([]rune(vm.Text)[:textMax])
	}
	if vm.Text != "" {
		var projTotal int
		var err error
		vm.Projects, projTotal, err = s.searchProjects(r, up, vm.Text)
		searchFailed(ctx, &vm, "proyectos", err)
		people, err := s.com.SearchPeople(ctx, vm.Text, vcomunidad.SearchPeopleLimit, vm.AgentFilter.On)
		searchFailed(ctx, &vm, "personas", err)
		for _, p := range people {
			ref := personRef(p.Handle, p.DisplayName, p.Kind)
			ref.Note = p.Bio
			vm.People = append(vm.People, ref)
		}
		orgs, err := s.com.SearchOrgs(ctx, vm.Text, vcomunidad.SearchOrgsLimit)
		searchFailed(ctx, &vm, "organizaciones", err)
		for _, o := range orgs {
			vm.Orgs = append(vm.Orgs, vbase.PersonRef{Handle: o.Slug, DisplayName: o.Name, Kind: "org", Href: "/" + o.Slug, Note: o.Description})
		}
		s.searchDiscussionsAndTopics(r, up, &vm)
		s.searchWiki(r, up, &vm)
		vm.Counts = map[string]string{
			"proyectos":   idioma.Numero(ctx, projTotal),
			"discusiones": idioma.Numero(ctx, vm.DiscTotal),
			"wiki":        idioma.Numero(ctx, vm.WikiTotal),
			"temas":       capCount(ctx, len(vm.Topics), vcomunidad.SearchTopicsLimit),
			"personas":    capCount(ctx, len(vm.People), vcomunidad.SearchPeopleLimit),
			"orgs":        capCount(ctx, len(vm.Orgs), vcomunidad.SearchOrgsLimit),
		}
		vm.Empty = projTotal+len(vm.People)+len(vm.Orgs)+vm.DiscTotal+vm.WikiTotal+len(vm.Topics) == 0 && vm.DiscProblem == "" && !vm.Failed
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
	s.render(w, r, http.StatusOK, vcomunidad.GlobalSearchPage(vm))
}

// searchFailed apunta que una parte de la búsqueda no se pudo hacer: la página lo dice en vez de darla por vacía.
func searchFailed(ctx context.Context, vm *vcomunidad.GlobalSearchVM, what string, err error) {
	if err == nil {
		return
	}
	slog.WarnContext(ctx, "búsqueda global", "parte", what, "error", err)
	vm.Failed = true
}

// searchProjects busca entre los proyectos que quien mira puede leer (no solo los que aparecen en el inicio).
// Devuelve las tarjetas de los primeros resultados y cuántos proyectos coinciden en total.
func (s *Server) searchProjects(r *http.Request, viewer *store.User, text string) ([]vbase.CardVM, int, error) {
	ctx := r.Context()
	ps, _, err := s.readableProjects(ctx, viewer)
	if err != nil {
		return nil, 0, err
	}
	needle := strings.ToLower(text)
	type hit struct {
		Id    uuid.UUID `json:"-"`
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
		ids[i] = h.Id
	}
	cards, err := s.com.CardsOf(ctx, ids)
	if err != nil {
		return nil, 0, err
	}
	order := map[uuid.UUID]int{}
	for i, id := range ids {
		order[id] = i
	}
	sort.SliceStable(cards, func(i, j int) bool { return order[cards[i].Project.ID] < order[cards[j].Project.ID] })
	return cardVMsIn(r.Context(), cards), total, nil
}
