package web

// «¿Listo para esta noche?» ({proyecto}/enjambre/listo): qué va a parar al enjambre antes de la mañana (internal/listo, lo
// mismo que la API). Solo lee; cada cosa enlaza a donde se arregla. Es de los miembros.

import (
	"net/http"

	"jighub/internal/listo"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) swarmReady(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil || !s.isMember(ctx, ref.Project, u) {
		s.notFound(w, r)
		return
	}
	actor, token := ctxActor(ctx)
	if !token {
		actor = actorOf(u)
	}
	vm := vbase.SwarmReadyVM{Base: ref.Base() + "/enjambre/listo"}
	hours, err := listo.ParseHours(r.URL.Query().Get("horas"))
	if err != nil {
		vm.Error = textos.OrgDReadyBadHours.T(ctx)
	}
	sources := listo.Sources{Sources: s.swarmVistaSources(), Freeze: s.freeze, MailOn: s.vivo.Mail}
	vm.R, err = sources.Load(ctx, actor, ref.Project, convProject(ref), ref.Base(), hours)
	if err != nil { // solo listo.ErrNotMember
		s.notFound(w, r)
		return
	}
	title := textos.OrgDReadyTitle.T(ctx)
	page, err := s.dbPage(ctx, ref, u, "enjambre", title,
		vbase.Crumb{Label: textos.OrgDSwarm.T(ctx), Href: ref.Base() + "/enjambre"}, vbase.Crumb{Label: title})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Page = page
	s.render(w, r, http.StatusOK, vbase.SwarmReadyPage(vm))
}
