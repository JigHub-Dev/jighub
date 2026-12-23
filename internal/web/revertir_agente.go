package web

// Revertir lo que un agente hizo mal (/agentes/{handle}/revertir): lo suyo que entró en el periodo y sigue en pie, por tandas,
// en los proyectos donde quien mira hoy puede revertir. Lo arma internal/parte y aquí solo se lee: cada tanda lleva a «revertir
// varios» (revertir_varios.go), que enseña qué pasaría, pide confirmar y revierte como siempre. Solo una persona en la web.

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/parte"
	"jighub/internal/rls"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /agentes/{handle}/revertir", s.acct(s.agentRevertView))
	})
}

// AgentRevertBatch es una tanda: el enlace a su vista previa y de qué @N a qué @N va.
type AgentRevertBatch struct {
	Href           string
	Count          int
	Newest, Oldest uint64
}

// AgentRevertProject es lo de un proyecto.
type AgentRevertProject struct {
	parte.StandingProject
	Parts []AgentRevertBatch
}

// AgentRevertVM es la página.
type AgentRevertVM struct {
	Page
	Form            SwarmReportVM
	Agent, Report   string
	Period          parte.Period
	Projects        []AgentRevertProject
	Closed, Omitted int
}

// periodQuery es el periodo pedido, para seguir con él en otra pantalla del agente; vacío si no se pidió o no valía.
func periodQuery(form SwarmReportVM) string {
	keep := url.Values{}
	if form.Since != "" {
		keep.Set("desde", form.Since)
	}
	if form.Hours != "" {
		keep.Set("horas", form.Hours)
	}
	if len(keep) == 0 || form.Error != "" {
		return ""
	}
	return "?" + keep.Encode()
}

// agentRevertHref es el enlace del informe a esta página; vacío si nada de lo que enseña lo puede revertir quien mira.
func (s *Server) agentRevertHref(r *http.Request, u store.User, vm AgentReportVM) string {
	ctx := r.Context()
	if _, token := ctxActor(ctx); token || u.Kind == "agent" {
		return ""
	}
	for _, p := range vm.R.Projects {
		if p.Lands > 0 && !p.Row.ArchivedAt.Valid && s.authz.Can(ctx, authz.ActorOf(u), authz.ProjectLand, authz.ProjectRes(p.Row)) {
			return "/agentes/" + url.PathEscape(vm.R.Agent) + "/revertir" + periodQuery(vm.Form)
		}
	}
	return ""
}

func (s *Server) agentRevertView(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	// Con un token (API, `jh`) la lista se pide a la API.
	if _, token := ctxActor(ctx); token {
		s.notFound(w, r)
		return
	}
	q := r.URL.Query()
	base := "/agentes/" + url.PathEscape(strings.ToLower(r.PathValue("handle")))
	vm := AgentRevertVM{Form: SwarmReportVM{Base: base + "/revertir", NoMark: true, Since: q.Get("desde"), Hours: q.Get("horas")}}
	now := time.Now()
	per, err := parte.Parse(vm.Form.Since, vm.Form.Hours, time.Time{}, now)
	if err != nil {
		vm.Form.Error = "El periodo no vale: la fecha tiene que ser pasada y las horas, de 1 a 720; no los dos a la vez. Se enseñan las últimas 24 horas."
		per, err = parte.Parse("", "", time.Time{}, now)
	}
	var list parte.Standing
	if err == nil {
		list, err = s.swarmReportSources().Standing(ctx, c.Actor, r.PathValue("handle"), per)
	}
	switch {
	case errors.Is(err, parte.ErrNoAgent), errors.Is(err, parte.ErrPeopleOnly):
		s.notFound(w, r)
		return
	case err != nil:
		slog.ErrorContext(ctx, "revertir lo de un agente", "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos armar la lista", "Falló la lectura y no se revirtió nada. Vuelve a cargar en unos segundos.")
		return
	}
	vm.Agent, vm.Period, vm.Closed, vm.Omitted = list.Agent, list.Period, list.Closed, list.Omitted
	vm.Report = base + "/informe" + periodQuery(vm.Form)
	for _, p := range list.Projects {
		x := AgentRevertProject{StandingProject: p}
		motives := make([]*string, len(x.Changes))
		for i := range x.Changes {
			motives[i] = &x.Changes[i].Motive
		}
		s.titleMotives(rls.WithOrg(ctx, p.Row.OrgID), p.Row.ID, motives...)
		for _, part := range p.Batches() {
			x.Parts = append(x.Parts, AgentRevertBatch{Href: revertManyLink(p.Path, part), Count: len(part), Newest: part[0], Oldest: part[len(part)-1]})
		}
		vm.Projects = append(vm.Projects, x)
	}
	vm.Page = s.pageFor(w, r, u, "Revertir lo de "+vm.Agent, "", Crumb{Label: "Agente " + vm.Agent}, Crumb{Label: "Informe", Href: vm.Report}, Crumb{Label: "Revertir"})
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, agentRevertPage(vm))
}
