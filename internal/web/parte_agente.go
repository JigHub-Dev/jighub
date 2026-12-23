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
		vm.Form.Error = "El periodo no vale: la fecha tiene que ser pasada y las horas, de 1 a 720; no los dos a la vez. Se enseñan las últimas 24 horas."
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
	vm.Page = s.pageFor(w, r, u, "Informe de "+vm.R.Agent, "", vbase.Crumb{Label: "Agente " + vm.R.Agent}, vbase.Crumb{Label: "Informe"})
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vbase.AgentReportPage(vm))
}

func (s *Server) agentReportDownload(w http.ResponseWriter, r *http.Request, u store.User) {
	if vm, good := s.agentReportLoad(w, r, u); good {
		s.swarmReportSend(w, parte.FileName(vm.R.Agent, vm.R.Period), vm.R.Markdown(strings.TrimRight(s.cfg.BaseURL, "/"), time.Now()))
	}
}
