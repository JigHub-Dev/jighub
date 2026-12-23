package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"

	"jighub/internal/codesearch"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// `/buscar/cambios`: buscar en los motivos de los cambios de todos los proyectos que quien mira puede leer, y la misma sintaxis
// en la pestaña Tronco de un proyecto (internal/codesearch/changes.go, docs/diseno/BUSCAR-CAMBIOS.md). La página entre
// proyectos pide sesión y gasta el hueco y la cuota de una búsqueda.

// GlobalChangesVM es el dato de la página.
type GlobalChangesVM struct {
	Page
	Q string

	Done               bool // se buscó
	ErrReason, ErrHint string

	Headline   string
	Summary    string
	Stopped    string
	Projects   []GlobalChangesProjectVM
	Unsearched []GlobalCodeSkipVM
	NextURL    string
	FirstURL   string
}

// GlobalChangesProjectVM es un proyecto con cambios hallados.
type GlobalChangesProjectVM struct {
	Name     string
	Href     string
	TrunkURL string // la misma búsqueda en su Tronco
	OlderURL string // lo anterior a lo que se ve; "" si no queda
	Rows     []GlobalChangeRow
}

// GlobalChangeRow es un cambio.
type GlobalChangeRow struct {
	Tx     uint64
	Href   string
	Kind   string // "" | reversión | importación
	Agent  string
	Motive string
	Task   string
	At     time.Time
	Notes  bool // la coincidencia está en las notas largas
	// Refs son las referencias automáticas del motivo, que ya es un enlace: van a su lado.
	Refs templ.Component
}

// globalChangesHref es la búsqueda de un texto en los cambios de todos los proyectos.
func globalChangesHref(q string) string {
	if q == "" {
		return "/buscar/cambios"
	}
	return "/buscar/cambios?" + url.Values{"q": {q}}.Encode()
}

func (s *Server) globalChanges(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	after := r.URL.Query().Get("sigue")
	vm := GlobalChangesVM{Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	vm.Page = s.liteUser(w, r, &u, "inicio", "Buscar cambios", Crumb{Label: "Buscar", Href: "/buscar"}, Crumb{Label: "Cambios"})
	if vm.Q == "" {
		s.render(w, r, http.StatusOK, globalChangesPage(vm))
		return
	}
	res, err := codesearch.ChangesEverywhere(ctx, s.authz, s.q, s.pool, actorOf(&u), vm.Q, after)
	if err != nil {
		var query *codesearch.QueryError
		switch {
		case errors.As(err, &query):
			vm.ErrReason, vm.ErrHint = query.Reason, query.Hint
		case errors.Is(err, codesearch.ErrBusy):
			vm.ErrReason, vm.ErrHint = "Hay demasiadas búsquedas a la vez.", "Espera unos segundos y vuelve a intentarlo."
		case errors.Is(err, codesearch.ErrQuota):
			vm.ErrReason, vm.ErrHint = "Has gastado mucho tiempo de búsqueda.", codesearch.QuotaHint(err)
		default:
			s.fail(w, r, http.StatusInternalServerError, "No pudimos buscar en los cambios", err.Error())
			return
		}
		s.render(w, r, limitStatus(w, r, err, http.StatusOK), globalChangesPage(vm))
		return
	}
	vm = globalChangesResult(vm, res, after)
	refs := s.listRefs(ctx)
	for i, h := range res.Hits { // vm.Projects va en el orden de res.Hits
		for j := range vm.Projects[i].Rows {
			vm.Projects[i].Rows[j].Refs = refs.beside(h.Project, vm.Projects[i].Rows[j].Motive)
		}
	}
	s.render(w, r, http.StatusOK, globalChangesPage(vm))
}

// globalChangesResult pasa lo hallado a lo que pinta la página.
func globalChangesResult(vm GlobalChangesVM, res codesearch.ChangesAcross, after string) GlobalChangesVM {
	vm.Done = true
	rest, _ := codesearch.SplitRange(vm.Q)
	trunk := func(base string) string { return base + "/tronco?" + url.Values{"q": {rest}}.Encode() }
	base := func(t codesearch.Target) string {
		return "/" + url.PathEscape(t.Org) + "/" + url.PathEscape(t.Project.Slug)
	}
	all := res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0
	for _, h := range res.Hits {
		b := base(h.Target)
		p := GlobalChangesProjectVM{Name: ui.FullName(h.Org, h.Project.Slug), Href: b, TrunkURL: trunk(b)}
		if h.Older > 0 {
			all = false
			p.OlderURL = trunk(b) + "&hasta=" + strconv.FormatInt(max(h.Older-1, 1), 10)
		}
		for _, c := range h.Changes {
			row := GlobalChangeRow{Tx: uint64(c.Tx), Href: txHref(b, uint64(c.Tx)), Agent: c.Agent, Motive: c.Motive, Task: c.Task, At: c.At, Notes: c.InNotes}
			switch c.Kind {
			case "revert":
				row.Kind = "reversión"
			case "import":
				row.Kind = "importación"
			}
			p.Rows = append(p.Rows, row)
		}
		vm.Projects = append(vm.Projects, p)
	}
	for _, x := range res.Unsearched {
		vm.Unsearched = append(vm.Unsearched, GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Project.Slug), SearchURL: trunk(base(x.Target)), Why: x.Why})
	}
	// Nunca se dice «no hay» sin haber mirado todo.
	switch {
	case res.Projects == 0:
		vm.Headline = "No hay proyectos donde buscar con esa consulta"
	case res.Matches == 0 && all:
		vm.Headline = "Sin coincidencias"
	case res.Matches == 0:
		vm.Headline = "Sin coincidencias en lo que se miró"
	case all:
		vm.Headline = plural(res.Matches, "cambio", "cambios")
	default:
		vm.Headline = "≥ " + plural(res.Matches, "cambio", "cambios")
	}
	vm.Summary = "Se buscó en " + plural(res.Searched, "proyecto", "proyectos") + " · " + textElapsed(res.Elapsed)
	if res.Stopped == codesearch.StopTime {
		vm.Stopped = "Se acabó el tiempo de esta búsqueda antes de llegar a todos los proyectos."
	}
	v := url.Values{"q": {vm.Q}}
	if after != "" {
		vm.FirstURL = "/buscar/cambios?" + v.Encode()
	}
	if res.Next != "" {
		v.Set("sigue", res.Next)
		vm.NextURL = "/buscar/cambios?" + v.Encode()
	}
	return vm
}

// trunkFilterWall es lo que puede tardar el filtro de texto del Tronco.
const trunkFilterWall = 5 * time.Second

// trunkByMotive aplica al Tronco lo que no es etiqueta: ni agente: (palabras, -palabra, -agente:, tipo:, desde:…). Devuelve los
// @N que cumplen (también `only` y el agente), los de una página desde `to`; nil si no hay nada que filtrar. problem dice por
// qué la búsqueda no se entiende. cut, si no es cero, es el @N hasta el que no se llegó a mirar.
func (s *Server) trunkByMotive(ctx context.Context, ref ProjectRef, st Status, to uint64, agent, text string, only []int64) (txs []int64, problem string, cut uint64, err error) {
	f, perr := codesearch.ParseChanges(text)
	if perr != nil {
		var query *codesearch.QueryError
		if !errors.As(perr, &query) {
			return nil, "", 0, perr
		}
		return []int64{}, strings.TrimSpace(query.Reason + " " + query.Hint), 0, nil
	}
	// Con `only`, el agente va aquí: la lista por @N no lo mira.
	if !f.Active() && (only == nil || agent == "") {
		return only, "", 0, nil
	}
	if agent != "" {
		f.Agents = append(f.Agents, strings.ToLower(agent))
	}
	s.refreshInline(ctx, ref.Project, st.Tip)
	if to == 0 || to > st.Tip {
		to = st.Tip
	}
	high := int64(to) + 1
	if f.Before > 0 && f.Before < high {
		high = f.Before
	}
	low := max(high-1-codesearch.ChangeWindow, 0)
	ctx, cancel := context.WithTimeout(ctx, trunkFilterWall)
	defer cancel()
	found, err := codesearch.ProjectChanges(ctx, s.pool, ref.Project.ID, f, low, high, only, trunkPageSize+1)
	if err != nil {
		return nil, "", 0, err
	}
	txs = make([]int64, len(found))
	for i, c := range found {
		txs[i] = c.Tx
	}
	if len(found) <= trunkPageSize {
		cut = uint64(low)
	}
	return txs, "", cut, nil
}
