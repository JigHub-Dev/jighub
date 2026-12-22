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
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// La página del enlace cuando el proyecto de jig se volvió a crear por fuera (accounts/identidad.go). Un proyecto de jighub es
// para siempre de un solo proyecto de jig: se puede desligar, y volver a enlazar solo con ese mismo.

// notifyDoubt avisa a la administración de la instalación de que hay que decidir sobre un proyecto (accounts.OnDoubt).
func (s *Server) notifyDoubt(ctx context.Context, p store.Project, createdMs int64, taken bool) {
	if s.vivo.hub == nil {
		return
	}
	ctx = rls.Maintenance(ctx, "aviso a la administración: un proyecto de jig se volvió a crear")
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

// JigLinkVM es la página del enlace de un proyecto con jig.
type JigLinkVM struct {
	Page         Page
	Ref          ProjectRef
	JigName      string // el nombre en jig por el que se pregunta
	Held         bool   // en duda; si no, desligado
	CanRelink    bool   // solo la administración de la instalación
	Same         bool   // jig tiene ahora el mismo proyecto de la fila: se puede volver a enlazar
	Seen         int64  // el proyecto de jig sobre el que se decide; 0 si no hay
	CreatedInJig string
	Registered   string
}

func (s *Server) jigLinkPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	p := ref.Project
	unlinked := p.JigdUnlinkedName != nil
	if p.JigdDoubtMs == nil && !unlinked {
		http.Redirect(w, r, ref.Base(), http.StatusSeeOther)
		return
	}
	actor := actorOf(u)
	if u == nil || !s.authz.Can(r.Context(), actor, authz.ProjectVisibility, authz.ProjectRes(p)) {
		s.notFound(w, r)
		return
	}
	vm := JigLinkVM{Ref: ref, JigName: p.JigdProject, Held: p.JigdDoubtMs != nil, CanRelink: actor.Admin, Registered: fechaHora(p.CreatedAt.Time)}
	vm.Page = Page{Title: "Enlace con jig · " + p.Name, User: u, Proj: &ref, Crumbs: []Crumb{{Label: p.Name, Href: ref.Base()}, {Label: "Enlace con jig"}}}
	vm.Page.FlashKind, vm.Page.Flash = s.avisoTake(w, r)
	switch {
	case vm.Held:
		vm.Seen = *p.JigdDoubtMs
	case vm.CanRelink: // lo que haya hoy en jig solo lo mira quien puede enlazarlo
		vm.JigName = *p.JigdUnlinkedName
		vm.Seen, vm.Same, _ = s.accounts.JigNow(r.Context(), p, vm.JigName)
	default:
		vm.JigName = *p.JigdUnlinkedName
	}
	if vm.Seen != 0 {
		vm.CreatedInJig = fechaHora(time.UnixMilli(vm.Seen))
	}
	s.render(w, r, http.StatusOK, jigLinkPage(vm))
}

func (s *Server) jigLinkDecide(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	seen, _ := strconv.ParseInt(formVal(r, "visto"), 10, 64)
	var err error
	done := ""
	switch formVal(r, "decision") {
	case "mismo":
		if !s.requireConfirmed(w, r, *u) { // da acceso al código que haya ahora en jig
			return
		}
		err = s.accounts.RelinkJigProject(r.Context(), c, ref.Project, seen)
		done = "Enlazado otra vez. Sigue privado."
		if was := ref.Project.JigdDoubtVisibility; was != nil && *was != authz.VisPrivate {
			done = "Enlazado otra vez. Antes era «" + authz.VisibilityLabel(*was) + "» y ahora es privado: cámbialo en Ajustes si quieres."
		}
	case "otro":
		err = s.accounts.UnlinkJigProject(r.Context(), c, ref.Project, seen)
		done = "Desligado. El proyecto que hay ahora en jig no se ha tocado."
	default:
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	s.forgetJig()
	to := ref.Base() + "/ajustes"
	if err != nil {
		to = ref.Base() + "/enlace"
	}
	s.finish(w, r, to, err, done)
}
