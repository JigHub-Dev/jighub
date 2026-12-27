package web

// La ayuda que no deja commits, en la página «Quién contribuye» y en el perfil. Las reglas son de community/reconocidas.go.

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) peopleCredits(ctx context.Context, vm *vbase.PeopleVM, u *store.User) {
	if u == nil {
		return
	}
	var err error
	if vm.Mine, err = s.com.CreditList(ctx, vm.Ref.Project.ID, &u.ID); err != nil {
		slog.ErrorContext(ctx, "ayudas reconocidas", "proyecto", vm.Ref.Project.ID, "error", err)
	}
	if vm.Ref.Project.ArchivedAt.Valid || !s.can(ctx, u, authz.ProjectSettings, vm.Ref) {
		return
	}
	vm.Maintains = true
	if vm.Noted, err = s.com.CreditList(ctx, vm.Ref.Project.ID, nil); err != nil {
		slog.ErrorContext(ctx, "ayudas reconocidas", "proyecto", vm.Ref.Project.ID, "error", err)
	}
}

func (s *Server) helpCreditSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	_, err := s.com.AddCredit(r.Context(), actorOf(&u), ref.Project, formVal(r, "cuenta"), formVal(r, "ayuda"))
	s.finish(w, r, ref.Base()+"/comunidad/gente", comErr(err), textos.ComunidadGenteAyudaAnotada.T(r.Context()))
}

func (s *Server) helpCreditDrop(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	maintains := !ref.Project.ArchivedAt.Valid && s.can(ctx, u, authz.ProjectSettings, ref)
	declined, err := s.com.RemoveCredit(ctx, actorOf(u), ref.Project, formVal(r, "cuenta"), "", maintains)
	done := textos.ComunidadGenteAyudaQuitada.T(ctx)
	if declined {
		done = textos.ComunidadGenteAyudaTeQuitaste.T(ctx)
	}
	s.finish(w, r, ref.Base()+"/comunidad/gente", comErr(err), done)
}

func (s *Server) helpCreditBack(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	err := s.com.RestoreCredits(r.Context(), actorOf(u), ref.Project, formVal(r, "cuenta"))
	s.finish(w, r, ref.Base()+"/comunidad/gente", comErr(err), textos.ComunidadGenteVuelveASalir.T(r.Context()))
}

// profileCredits es la ayuda reconocida de who en los proyectos que quien mira puede leer; visible son los de profileVisible.
func (s *Server) profileCredits(ctx context.Context, who store.User, visible []store.Project) []vbase.CreditLine {
	byID := map[uuid.UUID]store.Project{}
	ids := make([]uuid.UUID, len(visible))
	for i, p := range visible {
		byID[p.ID], ids[i] = p, p.ID
	}
	found, err := s.com.AccountCredits(ctx, who, ids, false)
	if err != nil {
		slog.ErrorContext(ctx, "ayudas reconocidas", "cuenta", who.ID, "error", err)
		return nil
	}
	orgs := make([]store.Organization, len(found))
	missing := make([]error, len(found))
	reads := make([]func(context.Context) error, len(found))
	for i, f := range found {
		reads[i] = func(ctx context.Context) error {
			orgs[i], missing[i] = s.q.GetOrg(ctx, byID[f.Project].OrgID)
			return nil
		}
	}
	_ = db.Juntas(ctx, reads...)
	var out []vbase.CreditLine
	for i, f := range found {
		p, org := byID[f.Project], orgs[i]
		if missing[i] != nil {
			continue
		}
		name := org.Slug + "/" + p.Slug
		out = append(out, vbase.CreditLine{Project: name, Href: "/" + name + "/comunidad/gente", Kinds: community.CreditNamesIn(ctx, f.Kinds)})
	}
	return out
}
