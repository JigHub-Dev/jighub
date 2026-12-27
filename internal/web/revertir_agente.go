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
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /agentes/{handle}/revertir", s.acct(s.agentRevertView))
	})
}

// periodQuery es el periodo pedido, para seguir con él en otra pantalla del agente; vacío si no se pidió o no valía.
func periodQuery(form vbase.SwarmReportVM) string {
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
func (s *Server) agentRevertHref(r *http.Request, u store.User, vm vbase.AgentReportVM) string {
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
	vm := vrevision.AgentRevertVM{Form: vbase.SwarmReportVM{Base: base + "/revertir", NoMark: true, Since: q.Get("desde"), Hours: q.Get("horas")}}
	now := time.Now()
	per, err := parte.Parse(vm.Form.Since, vm.Form.Hours, time.Time{}, now)
	if err != nil {
		vm.Form.Error = textos.RevisionPropuestasPeriodoNoVale.T(ctx)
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
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionPropuestasNoArmamosLaLista.T(ctx), textos.RevisionPropuestasFalloLaLectura.T(ctx))
		return
	}
	vm.Agent, vm.Period, vm.Closed, vm.Omitted = list.Agent, list.Period, list.Closed, list.Omitted
	vm.Report = base + "/informe" + periodQuery(vm.Form)
	for _, p := range list.Projects {
		x := vrevision.AgentRevertProject{StandingProject: p}
		motives := make([]*string, len(x.Changes))
		for i := range x.Changes {
			motives[i] = &x.Changes[i].Motive
		}
		s.titleMotives(rls.WithOrg(ctx, p.Row.OrgID), p.Row.ID, motives...)
		for _, part := range p.Batches() {
			x.Parts = append(x.Parts, vrevision.AgentRevertBatch{Href: vrevision.RevertManyLink(p.Path, part), Count: len(part), Newest: part[0], Oldest: part[len(part)-1]})
		}
		vm.Projects = append(vm.Projects, x)
	}
	vm.Page = s.pageFor(w, r, u, textos.RevisionPropuestasRevertirLoDe.T(ctx, vm.Agent), "", vbase.Crumb{Label: textos.RevisionPropuestasAgenteNombre.T(ctx, vm.Agent)}, vbase.Crumb{Label: textos.RevisionPropuestasInforme.T(ctx), Href: vm.Report}, vbase.Crumb{Label: textos.RevisionPropuestasRevertir.T(ctx)})
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, vrevision.AgentRevertPage(vm))
}
