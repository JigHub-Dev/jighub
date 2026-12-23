package web

// La ayuda que no deja commits, en la página «Quién contribuye» y en el perfil. Las reglas son de community/reconocidas.go.

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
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
	s.finish(w, r, ref.Base()+"/comunidad/gente", comErr(err), "Ayuda anotada.")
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
	done := "Ayuda quitada."
	if declined {
		done = "Te quitaste de los reconocimientos de este proyecto."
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
	s.finish(w, r, ref.Base()+"/comunidad/gente", comErr(err), "Vuelve a salir.")
}

// profileCredits es la ayuda reconocida de who en los proyectos que quien mira puede leer.
func (s *Server) profileCredits(ctx context.Context, viewer *store.User, who store.User) []vbase.CreditLine {
	projects, ids := s.visibleProjects(ctx, viewer)
	byID := map[uuid.UUID]store.Project{}
	for _, p := range projects {
		byID[p.ID] = p
	}
	found, err := s.com.AccountCredits(ctx, who, ids, false)
	if err != nil {
		slog.ErrorContext(ctx, "ayudas reconocidas", "cuenta", who.ID, "error", err)
		return nil
	}
	var out []vbase.CreditLine
	for _, f := range found {
		p := byID[f.Project]
		org, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			continue
		}
		name := org.Slug + "/" + p.Slug
		out = append(out, vbase.CreditLine{Project: name, Href: "/" + name + "/comunidad/gente", Kinds: community.CreditNames(f.Kinds)})
	}
	return out
}
