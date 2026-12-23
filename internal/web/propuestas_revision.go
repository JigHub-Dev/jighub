package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Pedir revisión de una propuesta. Lo hace quien la propuso o quien puede unir, y solo se le puede pedir a quien puede unir en
// el proyecto: la respuesta es la misma para una cuenta que no existe y para una que no puede, para no decir quién hay.

// Quien la propuso sin ser miembro no puede: la respuesta le diría quién une en el proyecto.
func (s *Server) mayAskReview(r *http.Request, ref ProjectRef, u store.User, pr proposals.Proposal) bool {
	return s.can(r.Context(), &u, authz.ProjectLand, ref) || pr.Author.ID == u.ID && s.isMember(r.Context(), ref.Project, &u)
}

// loadReviewers pone en la vista a quién se le pidió, si quien mira puede saberlo.
func (s *Server) loadReviewers(ctx context.Context, ref ProjectRef, vm *PropVM, member bool) error {
	all, err := s.props.ReviewRequests(ctx, ref.Project, vm.P.Number)
	if err != nil {
		return err
	}
	asked := slices.ContainsFunc(all, func(q proposals.ReviewRequest) bool { return q.UserID == vm.Me })
	if member || asked || vm.CanAsk {
		vm.Reviewers = all
	}
	return nil
}

// reviewAccount es la cuenta que nombra el formulario.
func (s *Server) reviewAccount(r *http.Request) (store.User, bool, error) {
	handle := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.FormValue("quien")), "@"))
	if handle == "" {
		return store.User{}, false, nil
	}
	u, err := antes.User(r.Context(), s.q, handle)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, false, nil
	}
	return u, err == nil, err
}

func (s *Server) propAskReview(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.mayAskReview(r, ref, u, pr) {
		s.done(w, r, ref, "nopuedes", "revisores")
		return
	}
	// Con barra es un equipo: «org/equipo».
	if name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(r.FormValue("quien")), "@")); strings.Contains(name, "/") {
		s.propAskTeam(w, r, ref, u, pr, name)
		return
	}
	target, found, err := s.reviewAccount(r)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos pedir la revisión", err.Error())
		return
	}
	// authz sobre la cuenta nombrada, no sobre quien pide.
	if !found || !s.authz.Can(r.Context(), actorOf(&target), authz.ProjectLand, authz.ProjectRes(ref.Project)) {
		s.done(w, r, ref, "rev-no", "revisores")
		return
	}
	asked, err := s.props.AskReview(r.Context(), ref.Project, pr, u, target)
	var rule *proposals.Error
	switch {
	case errors.As(err, &rule):
		s.done(w, r, ref, "rev-regla", "revisores")
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos pedir la revisión", err.Error())
	case !asked:
		s.done(w, r, ref, "ya-pedida", "revisores")
	default:
		s.done(w, r, ref, "rev-pedida", "revisores")
	}
}

// propAskTeam pide la revisión a las personas de un equipo que pueden unir aquí.
func (s *Server) propAskTeam(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, pr proposals.Proposal, name string) {
	org, team, _ := strings.Cut(name, "/")
	asked, found, err := s.props.AskTeamReview(r.Context(), ref.Project, pr, u, org, team, func(t store.User) bool {
		return s.authz.Can(r.Context(), actorOf(&t), authz.ProjectLand, authz.ProjectRes(ref.Project))
	})
	var rule *proposals.Error
	switch {
	case errors.As(err, &rule):
		s.done(w, r, ref, "rev-regla", "revisores")
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos pedir la revisión", err.Error())
	case !found:
		s.done(w, r, ref, "rev-sin-equipo", "revisores")
	case asked == 0:
		s.done(w, r, ref, "rev-equipo-nadie", "revisores")
	default:
		s.done(w, r, ref, "rev-equipo", "revisores")
	}
}

func (s *Server) propDropReview(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	target, found, err := s.reviewAccount(r)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos retirar la petición", err.Error())
		return
	}
	// La persona a la que se le pidió también puede quitarse.
	if !s.mayAskReview(r, ref, u, pr) && (!found || target.ID != u.ID) {
		s.done(w, r, ref, "nopuedes", "revisores")
		return
	}
	code := "sin-solicitud"
	if found {
		removed, err := s.props.DropReview(r.Context(), ref.Project, pr.Number, target.ID, reopenActor(r.Context(), &u))
		if errors.Is(err, proposals.ErrNotYourReviewRequest) {
			s.fail(w, r, http.StatusForbidden, "No se retiró la petición", firstUpper(err.Error())+".")
			return
		}
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos retirar la petición", err.Error())
			return
		}
		if removed {
			code = "retirada"
		}
	}
	s.done(w, r, ref, code, "revisores")
}
