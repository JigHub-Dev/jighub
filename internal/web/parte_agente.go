package web

// El informe de un agente en un periodo (/agentes/{handle}/informe): qué entró, qué le revirtieron y por qué, y qué dejó a
// medias. Lo arma internal/parte, lo mismo que la API. La cronología entera de sus acciones es la de «actividad».

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"jighub/internal/parte"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /agentes/{handle}/informe", s.needUser(s.agentReportView))
		g.HandleFunc("GET /agentes/{handle}/informe/markdown", s.needUser(s.agentReportDownload))
	})
}

func (s *Server) agentReportLoad(w http.ResponseWriter, r *http.Request, u store.User) (vbase.AgentReportVM, bool) {
	q := r.URL.Query()
	vm := vbase.AgentReportVM{Form: vbase.SwarmReportVM{Base: "/agentes/" + url.PathEscape(r.PathValue("handle")) + "/informe", NoMark: true,
		Since: q.Get("desde"), Hours: q.Get("horas")}}
	now := time.Now()
	per, err := parte.Parse(vm.Form.Since, vm.Form.Hours, time.Time{}, now)
	if err != nil {
		vm.Form.Error = textos.EnjambrePartePeriodoNoVale24.T(r.Context())
		per, err = parte.Parse("", "", time.Time{}, now)
	}
	if err == nil {
		vm.R, err = s.swarmReportSources().Agent(r.Context(), swarmReportActor(r, u), r.PathValue("handle"), per)
	}
	switch {
	case errors.Is(err, parte.ErrNoAgent):
		s.notFound(w, r)
		return vm, false
	case err != nil:
		s.swarmReportBroken(w, r, err)
		return vm, false
	}
	return vm, true
}

func (s *Server) agentReportView(w http.ResponseWriter, r *http.Request, u store.User) {
	vm, good := s.agentReportLoad(w, r, u)
	if !good {
		return
	}
	vm.Contain = s.containHref(r, u, vm)
	vm.Revert = s.agentRevertHref(r, u, vm)
	vm.Page = s.pageFor(w, r, u, textos.EnjambreParteInformeDe.T(r.Context(), vm.R.Agent), "", vbase.Crumb{Label: textos.EnjambreParteCrumbAgente.T(r.Context(), vm.R.Agent)}, vbase.Crumb{Label: textos.EnjambreParteInforme.T(r.Context())})
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vbase.AgentReportPage(vm))
}

func (s *Server) agentReportDownload(w http.ResponseWriter, r *http.Request, u store.User) {
	if vm, good := s.agentReportLoad(w, r, u); good {
		s.swarmReportSend(w, parte.FileName(vm.R.Agent, vm.R.Period), vm.R.Markdown(r.Context(), strings.TrimRight(s.cfg.BaseURL, "/"), time.Now()))
	}
}
