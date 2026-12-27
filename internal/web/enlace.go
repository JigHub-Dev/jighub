package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// La página del enlace cuando el proyecto de jig se volvió a crear por fuera (accounts/identidad.go). Un proyecto de jighub es
// para siempre de un solo proyecto de jig: se puede desligar, y volver a enlazar solo con ese mismo.

// visibilityName es authz.VisibilityLabel en el idioma de ctx.
func visibilityName(ctx context.Context, v string) string {
	switch v {
	case authz.VisPublic:
		return textos.ComunPublico.T(ctx)
	case authz.VisInternal:
		return textos.CuentasConectarInterno.T(ctx)
	}
	return textos.ComunPrivado.T(ctx)
}

// notifyDoubt avisa a la administración de la instalación de que hay que decidir sobre un proyecto (accounts.OnDoubt).
func (s *Server) notifyDoubt(ctx context.Context, p store.Project, createdMs int64, taken bool) {
	if s.vivo.hub == nil {
		return
	}
	ctx = rls.Maintenance(ctx, "aviso a la administración: un proyecto de jig se volvió a crear") // idioma: no
	admins, err := s.q.ListActiveInstanceAdmins(ctx)
	org, oerr := s.q.GetOrg(ctx, p.OrgID)
	if owners, err := s.q.ListOrgOwnerIDs(ctx, p.OrgID); err == nil { // quien puede decir «es otro»
		for _, id := range owners {
			if !slices.Contains(admins, id) {
				admins = append(admins, id)
			}
		}
	}
	roles, rerr := s.q.ListProjectRoles(ctx, p.ID) // y quien figura como dueño del proyecto, que ve la página
	for _, r := range roles {
		if r.UserID != nil && r.UserKind == "person" && r.Role == string(authz.RoleOwner) && !slices.Contains(admins, *r.UserID) {
			admins = append(admins, *r.UserID)
		}
	}
	if err != nil || oerr != nil || rerr != nil {
		slog.ErrorContext(ctx, "identidad en jig: no se pudo avisar a la administración", "error", errors.Join(err, oerr, rerr))
		return
	}
	body := "En jig ese nombre es ahora otro proyecto. El registro quedó privado, sin escribir en jig y con el espejo pausado."
	if taken {
		body = "En jig ese nombre es ahora otro proyecto, que ya tiene registrado otra fila. El registro viejo quedó privado y con el espejo pausado."
	}
	if _, err := s.vivo.hub.Publish(ctx, notify.Event{
		Project: p, OrgSlug: org.Slug, Kind: notify.KindDecision, Targets: admins, Subject: "jig-enlace",
		Title: org.Slug + "/" + p.Slug + " perdió su proyecto de jig", Body: body, Href: "/" + org.Slug + "/" + p.Slug + "/enlace",
		Key: fmt.Sprintf("jig-duda:%s:%d", p.ID, createdMs),
	}); err != nil {
		slog.ErrorContext(ctx, "identidad en jig: no se pudo avisar a la administración", "error", err)
	}
}

func (s *Server) jigLinkPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	p := ref.Project
	unlinked := p.JigdUnlinkedName != nil
	if p.JigdDoubtMs == nil && !unlinked {
		http.Redirect(w, r, ref.Base(), http.StatusSeeOther)
		return
	}
	actor := actorOf(u)
	if u == nil || !s.authz.Can(r.Context(), actor, authz.ProjectArchive, authz.ProjectRes(p)) {
		s.notFound(w, r)
		return
	}
	vm := vbase.JigLinkVM{Ref: ref, JigName: p.JigdProject, Held: p.JigdDoubtMs != nil, CanRelink: actor.Admin, Registered: idioma.DiaHora(r.Context(), p.CreatedAt.Time.Local())}
	vm.Page = vbase.Page{Title: textos.CuentasConectarEnlaceConJigDe.T(r.Context(), p.Name), User: u, Proj: &ref, Crumbs: []vbase.Crumb{{Label: p.Name, Href: ref.Base()}, {Label: textos.CuentasConectarEnlaceConJig.T(r.Context())}}}
	vm.Page.FlashKind, vm.Page.Flash = s.avisoTake(w, r)
	switch {
	case vm.Held:
		vm.Seen = *p.JigdDoubtMs
	case vm.CanRelink: // lo que haya hoy en jig solo lo mira quien puede enlazarlo
		vm.JigName = *p.JigdUnlinkedName
		var err error
		if vm.Seen, vm.Same, err = s.accounts.JigNow(r.Context(), p, vm.JigName); err != nil {
			slog.ErrorContext(r.Context(), "identidad en jig: no se pudo mirar el proyecto", "proyecto", p.Slug, "error", err)
			vm.Unread = true
		}
	default:
		vm.JigName = *p.JigdUnlinkedName
	}
	if vm.Seen != 0 {
		vm.CreatedInJig = idioma.DiaHora(r.Context(), time.UnixMilli(vm.Seen).Local())
	}
	s.render(w, r, http.StatusOK, vbase.JigLinkPage(vm))
}

func (s *Server) jigLinkDecide(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	seen, _ := strconv.ParseInt(formVal(r, "visto"), 10, 64)
	var err error
	done := ""
	switch formVal(r, "decision") {
	case "mismo":
		err = s.accounts.RelinkJigProject(r.Context(), c, ref.Project, seen)
		done = textos.CuentasConectarEnlazado.T(r.Context())
		if was := ref.Project.JigdDoubtVisibility; was != nil && *was != authz.VisPrivate {
			done = textos.CuentasConectarEnlazadoAntesEra.T(r.Context(), visibilityName(r.Context(), *was))
		}
	case "otro":
		err = s.accounts.UnlinkJigProject(r.Context(), c, ref.Project, seen)
		done = textos.CuentasConectarDesligado.T(r.Context())
	default:
		s.fail(w, r, http.StatusBadRequest, textos.CuentasConectarFormularioRaro.T(r.Context()), textos.CuentasConectarRecargaEIntentalo.T(r.Context()))
		return
	}
	s.forgetJig()
	to := ref.Base() + "/ajustes"
	if err != nil {
		to = ref.Base() + "/enlace"
	}
	s.finish(w, r, to, err, done)
}
