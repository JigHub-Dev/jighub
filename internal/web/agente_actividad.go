package web

// «¿Qué ha hecho mi agente?» (internal/bitacora): la cronología y el resumen de un agente. La abre quien responde por él y,
// bajo /orgs/{org}, también quien es dueña de la organización, que solo ve lo de ella.

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/bitacora"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /ajustes/agentes/{handle}/actividad", s.acct(s.agentActivityView))
		g.HandleFunc("GET /orgs/{org}/agentes/{handle}/actividad", s.acct(s.agentActivityView))
		g.HandleFunc("GET /orgs/{org}/actividad-de-agentes", s.acct(s.agentActivityPick))
	})
}

// agentActivityPick lleva al agente que se escribió en la página de agentes de una organización.
func (s *Server) agentActivityPick(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	handle := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("agente")), "@"))
	if handle == "" || handle == "." || handle == ".." || strings.Contains(handle, "/") {
		s.notFound(w, r)
		return
	}
	http.Redirect(w, r, "/orgs/"+url.PathEscape(r.PathValue("org"))+"/agentes/"+url.PathEscape(handle)+"/actividad", http.StatusSeeOther)
}

func (s *Server) agentActivityView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	q := r.URL.Query()
	handle, org := r.PathValue("handle"), r.PathValue("org")
	vm := vrevision.AgentActivityVM{Handle: handle, Base: r.URL.Path, From: q.Get("desde"), To: q.Get("hasta"), Project: q.Get("proyecto"), Kind: q.Get("tipo")}
	vm.Back = "/ajustes/agentes/" + url.PathEscape(handle)
	if org != "" {
		vm.Back = "/orgs/" + url.PathEscape(org) + "/agentes"
	}
	from, until, err := bitacora.Period(vm.From, vm.To, q.Get("dias"), time.Now())
	if err == nil {
		vm.Report, err = bitacora.New(s.pool, s.authz).Read(r.Context(), c.Actor, handle,
			bitacora.Filter{From: from, Until: until, Org: org, Project: vm.Project, Kind: vm.Kind})
	}
	var bad bitacora.BadFilter
	switch {
	case errors.Is(err, bitacora.ErrNotFound):
		s.notFound(w, r)
		return
	case errors.As(err, &bad), errors.Is(err, bitacora.ErrNoProject):
		vm.Problem = idioma.Mensaje(r.Context(), err)
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionAgentesActividadNoLeimos.T(r.Context()), textos.RevisionAgentesActividadFalloBase.T(r.Context()))
		return
	}
	vm.Page = s.pageFor(w, r, u, textos.RevisionAgentesActividadDe.T(r.Context(), handle), "ajustes", vbase.Crumb{Label: textos.RevisionAgentesActividadAgente.T(r.Context(), handle), Href: vm.Back}, vbase.Crumb{Label: textos.RevisionAgentesActividad.T(r.Context())})
	noStore(w)
	s.render(w, r, http.StatusOK, vrevision.AgentActivityPage(vm))
}
