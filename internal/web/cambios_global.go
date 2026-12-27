package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/mensaje"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// `/buscar/cambios`: buscar en los motivos de los cambios de todos los proyectos que quien mira puede leer, y la misma sintaxis
// en la pestaña Tronco de un proyecto (internal/codesearch/changes.go, docs/diseno/BUSCAR-CAMBIOS.md). La página entre
// proyectos pide sesión y gasta el hueco y la cuota de una búsqueda.

func (s *Server) globalChanges(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	after := r.URL.Query().Get("sigue")
	vm := vbase.GlobalChangesVM{Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	vm.Page = s.liteUser(w, r, &u, "inicio", textos.RevisionAgentesCambiosTitulo.T(ctx), vbase.Crumb{Label: textos.ComunBuscar.T(ctx), Href: "/buscar"}, vbase.Crumb{Label: textos.ComunCambios.T(ctx)})
	if vm.Q == "" {
		s.render(w, r, http.StatusOK, vbase.GlobalChangesPage(vm))
		return
	}
	res, err := codesearch.ChangesEverywhere(ctx, s.authz, s.q, s.pool, actorOf(&u), vm.Q, after)
	if err != nil {
		var query *codesearch.QueryError
		switch {
		case errors.As(err, &query):
			vm.ErrReason, vm.ErrHint = query.Explica(ctx)
		case errors.Is(err, codesearch.ErrBusy):
			vm.ErrReason, vm.ErrHint = textos.RevisionAgentesCambiosMuchas.T(ctx), textos.RevisionAgentesCambiosEspera.T(ctx)
		case errors.Is(err, codesearch.ErrQuota):
			vm.ErrReason, vm.ErrHint = textos.RevisionAgentesCambiosCuota.T(ctx), codesearch.QuotaHintFor(ctx, err)
		default:
			s.fail(w, r, http.StatusInternalServerError, textos.RevisionAgentesCambiosNoBuscamos.T(ctx), err.Error())
			return
		}
		s.render(w, r, limitStatus(w, r, err, http.StatusOK), vbase.GlobalChangesPage(vm))
		return
	}
	vm = globalChangesResult(ctx, vm, res, after)
	refs := s.listRefs(ctx)
	for i, h := range res.Hits { // vm.Projects va en el orden de res.Hits
		s.signGlobal(rls.WithOrg(ctx, h.Project.OrgID), h.Project.ID, vm.Projects[i].Rows)
		for j := range vm.Projects[i].Rows {
			vm.Projects[i].Rows[j].Refs = refs.beside(h.Project, vm.Projects[i].Rows[j].Motive)
		}
	}
	s.render(w, r, http.StatusOK, vbase.GlobalChangesPage(vm))
}

// globalChangesResult pasa lo hallado a lo que pinta la página.
func globalChangesResult(ctx context.Context, vm vbase.GlobalChangesVM, res codesearch.ChangesAcross, after string) vbase.GlobalChangesVM {
	vm.Done = true
	rest, _ := codesearch.SplitRange(vm.Q)
	trunk := func(base string) string { return base + "/tronco?" + url.Values{"q": {rest}}.Encode() }
	base := func(t codesearch.Target) string {
		return "/" + url.PathEscape(t.Org) + "/" + url.PathEscape(t.Project.Slug)
	}
	all := res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0
	for _, h := range res.Hits {
		b := base(h.Target)
		p := vbase.GlobalChangesProjectVM{Name: ui.FullName(h.Org, h.Project.Slug), Href: b, TrunkURL: trunk(b)}
		if h.Older > 0 {
			all = false
			p.OlderURL = trunk(b) + "&hasta=" + strconv.FormatInt(max(h.Older-1, 1), 10)
		}
		for _, c := range h.Changes {
			row := vbase.GlobalChangeRow{Tx: uint64(c.Tx), Href: vbase.TxHref(b, uint64(c.Tx)), Agent: c.Agent, Motive: mensaje.EnIdioma(ctx, textos.MotivoGuardado(ctx, mensaje.Titulo(c.Motive))), Task: c.Task, At: c.At, Notes: c.InNotes}
			switch c.Kind {
			case "revert":
				row.Kind = textos.RevisionAgentesCambiosReversion.T(ctx)
			case "import":
				row.Kind = textos.RevisionAgentesCambiosImportacion.T(ctx)
			}
			if c.Declared {
				row.Kind = strings.TrimPrefix(row.Kind+" · "+textos.RevisionAgentesCambiosDeclarado.T(ctx), " · ")
			}
			p.Rows = append(p.Rows, row)
		}
		vm.Projects = append(vm.Projects, p)
	}
	for _, x := range res.Unsearched {
		vm.Unsearched = append(vm.Unsearched, vbase.GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Project.Slug), SearchURL: trunk(base(x.Target)), Why: x.Porque(ctx)})
	}
	// Nunca se dice «no hay» sin haber mirado todo.
	switch {
	case res.Projects == 0:
		vm.Headline = textos.RevisionAgentesCambiosSinProyectos.T(ctx)
	case res.Matches == 0 && all:
		vm.Headline = textos.RevisionAgentesCambiosSin.T(ctx)
	case res.Matches == 0:
		vm.Headline = textos.RevisionAgentesCambiosSinMirado.T(ctx)
	case all:
		vm.Headline = textos.RevisionAgentesCambiosTotal.T(ctx, res.Matches)
	default:
		vm.Headline = "≥ " + textos.RevisionAgentesCambiosTotal.T(ctx, res.Matches)
	}
	vm.Summary = textos.RevisionAgentesCambiosBuscado.T(ctx, res.Searched) + " · " + vcodigo.TextElapsed(res.Elapsed)
	if res.Stopped == codesearch.StopTime {
		vm.Stopped = textos.RevisionAgentesCambiosSinTiempo.T(ctx)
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
func (s *Server) trunkByMotive(ctx context.Context, ref vbase.ProjectRef, st vbase.Status, to uint64, agent, text string, only []int64) (txs []int64, problem string, cut uint64, err error) {
	f, perr := codesearch.ParseChanges(text)
	if perr != nil {
		var query *codesearch.QueryError
		if !errors.As(perr, &query) {
			return nil, "", 0, perr
		}
		reason, hint := query.Explica(ctx)
		return []int64{}, strings.TrimSpace(reason + " " + hint), 0, nil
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
