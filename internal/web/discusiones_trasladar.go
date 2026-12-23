package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Trasladar una discusión a otro proyecto de la organización (internal/issues/traslado_discusion.go). Es de quien mantiene
// los dos proyectos (project.settings).

func init() {
	auditLabels[audit.DiscussionTransferred] = "Trasladó una discusión a otro proyecto"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/trasladar", s.project(s.writer(authz.ProjectSettings, s.discussionTransfer)))
	})
}

// discussionMovedHref es la dirección de una discusión de otro proyecto de la misma organización.
func discussionMovedHref(ref ProjectRef, slug string, n int) string {
	return "/" + ref.Org.Slug + "/" + slug + "/discusiones/" + strconv.Itoa(n)
}

// redirectMovedDiscussion lleva la dirección de una discusión trasladada a la de hoy, salvo que se pida el original
// (`?original`) o quien mira no pueda leer el destino. true: ya respondió.
func (s *Server) redirectMovedDiscussion(w http.ResponseWriter, r *http.Request, ref ProjectRef, n int32) bool {
	if _, original := r.URL.Query()["original"]; original {
		return false
	}
	ctx := r.Context()
	m, moved, err := s.issues.DiscussionMovedTo(ctx, ref.Project.ID, int(n))
	if err != nil || !moved || !conv.CanRead(ctx, ref.Project.ID, m.ToProjectID) {
		return false
	}
	http.Redirect(w, r, discussionMovedHref(ref, m.ToProject, m.ToNumber), http.StatusPermanentRedirect)
	return true
}

// loadDiscussionTransfer pone en la página de dónde vino y a dónde fue, y los destinos para quien puede trasladarla.
func (s *Server) loadDiscussionTransfer(ctx context.Context, vm *DiscussionVM, u *store.User) error {
	info, err := s.issues.DiscussionTransferInfo(ctx, convProject(vm.Ref), int(vm.D.Number))
	if err != nil {
		return err
	}
	vm.Transfer = info
	if info.To != nil { // el original ya no se cierra, reabre ni convierte
		vm.CanManage, vm.CanConvert = false, false
		return nil
	}
	if u == nil || vm.D.Hidden || !s.can(ctx, u, authz.ProjectSettings, vm.Ref) {
		return nil
	}
	all, err := s.authz.VisibleProjects(ctx, actorOf(u))
	if err != nil {
		return err
	}
	for _, p := range all {
		if p.OrgID != vm.Ref.Org.ID || p.ID == vm.Ref.Project.ID || p.ArchivedAt.Valid || !p.DiscussionsOn || p.DiscussionsReadOnly {
			continue
		}
		if s.can(ctx, u, authz.ProjectSettings, ProjectRef{Org: vm.Ref.Org, Project: p}) {
			vm.Targets = append(vm.Targets, TransferTarget{Slug: p.Slug, Name: p.Name, Visibility: p.Visibility, JigdProject: p.JigdProject})
		}
	}
	return nil
}

// discussionTransfer: POST discusiones/{n}/trasladar.
func (s *Server) discussionTransfer(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	d, _, ok := s.discussionOf(w, r, ref, u)
	if !ok {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	if !s.formOrFail(w, r) {
		return
	}
	no := func(msg string) { s.finish(w, r, base, errString(msg), "") }
	slug := r.PostFormValue("proyecto")
	if slug == "" {
		no("Elige a qué proyecto se traslada.")
		return
	}
	dest, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: ref.Org.ID, Slug: slug})
	if err != nil || !s.canView(ctx, dest, &u) { // un proyecto que no se puede leer es como uno que no existe
		no("Ese proyecto no existe en la organización.")
		return
	}
	destRef := ProjectRef{Org: ref.Org, Project: dest}
	if !s.can(ctx, &u, authz.ProjectSettings, destRef) {
		no("Para trasladar una discusión tienes que mantener los dos proyectos.")
		return
	}
	if dest.DiscussionsOn { // un destino sin discusiones todavía no tiene categorías
		if _, err := s.com.Categories(ctx, dest.ID); err != nil {
			s.finish(w, r, base, err, "")
			return
		}
	}
	res, err := s.issues.TransferDiscussion(ctx, convProject(ref), int(d.Number), convProject(destRef), convActor(u), issues.DiscussionMoveInput{
		Category: strings.TrimSpace(r.PostFormValue("categoria")), ConfirmWider: r.PostFormValue("publicar") == "si",
	})
	if err != nil {
		for _, known := range []error{issues.ErrDiscussionNotFound, issues.ErrDiscussionSame, issues.ErrDiscussionProject, issues.ErrDiscussionMoved,
			issues.ErrDiscussionHidden, issues.ErrDiscussionReported, issues.ErrDiscussionCategory, issues.ErrDiscussionWider, issues.ErrDiscussionChanged} {
			if errors.Is(err, known) {
				no(capitalize(known.Error()) + ".")
				return
			}
		}
		s.finish(w, r, base, err, "")
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: audit.DiscussionTransferred, ResourceKind: "discussion", ResourceID: discussionReportID(ref, d.Number), IP: clientIP(r),
		Detail: map[string]any{"destino": ref.Org.Slug + "/" + dest.Slug + "#" + strconv.Itoa(res.Number)}}.By(authz.ActorOf(u)))
	s.finish(w, r, discussionMovedHref(ref, dest.Slug, res.Number), nil, "Discusión trasladada. La dirección anterior lleva aquí.")
}
