package web

// Apartar una tarea para empezar (community/apartar.go): la caja «Quién la lleva» de la página
// del issue y el panel de la moderación donde quien mantiene lo enciende. Todo son formularios.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// ClaimBoxVM es la caja de un issue que se puede apartar o que alguien lleva.
type ClaimBoxVM struct {
	Claim    *community.TaskClaim // nil: nadie
	Mine     bool                 // quien mira puede soltarla
	CanClaim bool
	Why      string // por qué quien mira no puede
	Login    bool   // no ha entrado
	Remove   bool   // quien mantiene puede quitarla
}

func (s *Server) registerApartar(p *http.ServeMux) {
	p.HandleFunc("POST /{org}/{proj}/issues/{n}/apartar", s.project(s.writer(authz.ProjectComment, s.claimTake)))
	p.HandleFunc("POST /{org}/{proj}/issues/{n}/apartar/soltar", s.project(s.writer(authz.ProjectComment, s.claimRelease)))
	p.HandleFunc("POST /{org}/{proj}/issues/{n}/apartar/quitar", s.project(s.claimRemove))
	p.HandleFunc("POST /{org}/{proj}/moderacion/apartar", s.project(s.claimSettingsSet))
}

// claimable dice si el issue lleva una de las dos etiquetas para empezar.
func claimable(i issues.Issue) bool {
	return slices.ContainsFunc(i.Labels, func(l labels.Label) bool {
		return strings.EqualFold(l.Name, labels.FirstChange) || strings.EqualFold(l.Name, labels.AgentReady)
	})
}

// claimBox es nil cuando no hay nada que enseñar: el proyecto no lo encendió, el issue está cerrado o no es de los que se apartan.
// Un fallo se apunta y deja la página sin la caja.
func (s *Server) claimBox(ctx context.Context, ref ProjectRef, u *store.User, i issues.Issue) *ClaimBoxVM {
	if !i.Open() || ref.Project.Visibility != "public" {
		return nil
	}
	cfg, err := s.com.ClaimSettingsOf(ctx, ref.Project.ID)
	if err != nil || !cfg.Enabled {
		return nil
	}
	cur, err := s.com.ClaimOf(ctx, ref.Project, i.Number)
	if err != nil || cur == nil && !claimable(i) {
		return nil
	}
	vm := &ClaimBoxVM{Login: u == nil}
	if cur != nil {
		vm.Mine = u != nil && (cur.UserID == u.ID || cur.OwnerID == u.ID)
		vm.Remove = u != nil && s.canModerate(ctx, u, ref)
		actor, ok := ctxActor(ctx)
		if !ok && u != nil {
			actor = actorOf(u)
		}
		list := []community.TaskClaim{*cur}
		if err := s.com.VeilClaims(ctx, actor, u, list); err != nil {
			return nil
		}
		vm.Claim = &list[0]
		return vm
	}
	if u == nil || !s.can(ctx, u, authz.ProjectComment, ref) {
		return vm
	}
	member, maintainer := s.comAccess(ctx, *u, ref.Project)
	switch err := s.com.CanClaim(ctx, ref.Project, ref.Org.Slug, *u, member || maintainer, i.Number); {
	case err == nil:
		vm.CanClaim = true
	case community.IsUser(err):
		vm.Why = err.Error()
	default:
		return nil
	}
	return vm
}

func (s *Server) claimAudit(r *http.Request, ref ProjectRef, u store.User, action string, n int) {
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: action, ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		Detail: map[string]any{"issue": n}, IP: clientIP(r)}.By(authz.ActorOf(u)))
}

func (s *Server) claimTake(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	n, ok := issueNum(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	member, maintainer := s.comAccess(r.Context(), u, ref.Project)
	_, created, err := s.com.ClaimTask(r.Context(), ref.Project, ref.Org.Slug, u, member || maintainer, n)
	if err == nil && created {
		s.claimAudit(r, ref, u, "issue.claim.take", n)
	}
	s.finish(w, r, issueBase(ref, n), comErr(err), "Apartada. Cuenta en un comentario cómo vas para que no caduque.")
}

func (s *Server) claimRelease(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	n, ok := issueNum(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	err := s.com.ReleaseClaim(r.Context(), ref.Project, u, n)
	if err == nil {
		s.claimAudit(r, ref, u, "issue.claim.release", n)
	}
	s.finish(w, r, issueBase(ref, n), comErr(err), "Soltada: ya la puede tomar otra persona.")
}

func (s *Server) claimRemove(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	n, ok := issueNum(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	err := s.com.RemoveClaim(r.Context(), ref.Project, *u, n)
	if err == nil {
		s.claimAudit(r, ref, *u, "issue.claim.remove", n)
	}
	s.finish(w, r, issueBase(ref, n), comErr(err), "Quitada: ya la puede tomar otra persona.")
}

func (s *Server) claimSettingsSet(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	in := community.ClaimSettings{Enabled: formVal(r, "activo") != "", Days: community.ClaimDaysDefault, PerPerson: community.ClaimPerPersonDefault}
	for _, f := range []struct {
		name string
		to   *int
	}{{"dias", &in.Days}, {"tope", &in.PerPerson}} {
		text := strings.TrimSpace(formVal(r, f.name))
		if text == "" {
			continue // vacío: el de fábrica
		}
		n, err := strconv.Atoi(text)
		if err != nil {
			s.finish(w, r, to, errString("Los días y el tope son números."), "")
			return
		}
		*f.to = n
	}
	err := s.com.SetClaimSettings(ctx, ref.Project, *u, in)
	if err == nil {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "issue.claim.settings", ResourceKind: "project", ResourceID: ref.Project.ID.String(),
			Detail: map[string]any{"activo": in.Enabled, "dias": in.Days, "tope": in.PerPerson}, IP: clientIP(r)}.By(authz.ActorOf(*u)))
	}
	done := "Guardado. No se pueden apartar tareas."
	if in.Enabled {
		done = "Guardado. Se pueden apartar las tareas para empezar."
	}
	s.finish(w, r, to, comErr(err), done)
}
