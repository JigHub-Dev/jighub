package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Revisar una propuesta (docs/diseno/REVISAR-PROPUESTAS.md). Quién puede opinar, retirar y descartar lo decide internal/proposals.

// propReviewVM carga la revisión para quien mira.
func (s *Server) propReviewVM(ctx context.Context, ref vbase.ProjectRef, u *store.User, vm *vbase.PropVM, member bool) error {
	st, err := s.props.ReviewState(ctx, ref.Project, vm.P)
	if err != nil {
		return err
	}
	if !member { // por qué no cuenta (un bloqueo, una cuenta desactivada) es de los miembros
		for i := range st.Standing {
			st.Standing[i].Why = ""
		}
	}
	vm.Rev.State = st
	vm.NoAuto = st.Missing(true) != ""
	if id := vm.P.ZoneBySuggester; id != nil {
		if who, err := s.q.GetUser(ctx, *id); err == nil {
			vm.Rev.ZoneBy = who.Handle
		}
	}
	if u == nil || vm.P.State != proposals.StateOpen || ref.Project.ArchivedAt.Valid {
		return nil
	}
	vm.Rev.CanDismiss = u.Kind != "agent" && vm.CV.X.CanSettings
	if vm.Rev.CanReview = vm.CV.X.CanComment; !vm.Rev.CanReview {
		return nil
	}
	if vm.Rev.Pending, err = s.conv.PendingCount(ctx, propSubject(s, ctx, ref, vm.P.Number), u.ID); err != nil {
		return err
	}
	if vm.Rev.OnlyComment, vm.Rev.NoApprove, err = s.props.ReviewRelation(ctx, ref.Project, *u, vm.P); err != nil || vm.Rev.OnlyComment || !vm.Rev.NoApprove {
		return err
	}
	x, err := s.props.SuggesterException(ctx, ref.Project, reopenActor(ctx, u), vm.P)
	if err != nil {
		return err
	}
	if x.Allowed {
		vm.Rev.NoApprove, vm.Rev.BySuggestion = false, true
		return nil
	}
	why, err := s.props.WhyNotYet(ctx, ref.Project, reopenActor(ctx, u), x)
	if why != nil {
		vm.Rev.SuggesterWhy = why(ctx)
	}
	return err
}

func propReviewHref(ref vbase.ProjectRef, number int) string {
	return ref.Base() + "/propuestas/" + strconv.Itoa(number) + "#revision"
}

func (s *Server) propVerdict(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	version, _ := strconv.Atoi(r.FormValue("version"))
	verdict, body := r.FormValue("veredicto"), r.FormValue("texto")
	_, err := s.props.SubmitVerdict(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, pr.Number,
		proposals.VerdictInput{Version: version, Verdict: verdict, Body: body, Actor: reopenActor(r.Context(), &u)})
	if err != nil {
		keep := func(vm *vbase.PropVM) { vm.Rev.Verdict, vm.Rev.Body = verdict, body }
		var moved *proposals.ErrVersionChanged
		switch {
		case errors.As(err, &moved), proposals.IsUserError(err), community.IsUser(err),
			errors.Is(err, conv.ErrLocked), errors.Is(err, conv.ErrEmpty), errors.Is(err, conv.ErrTooLong):
			if now, ok := s.propLoad(w, r, ref); ok {
				s.propPage(w, r, ref, &u, now, "resumen", auth.Mensaje(r.Context(), err), limitStatus(w, r, err, statusRejected), keep)
			}
		default:
			s.commentFail(w, r, ref, err)
		}
		return
	}
	switch verdict {
	case proposals.VerdictApprove:
		s.setFlash(w, "prop-visto-bueno")
	case proposals.VerdictChanges:
		s.setFlash(w, "prop-cambios-pedidos")
	default:
		s.setFlash(w, "prop-comentada")
	}
	http.Redirect(w, r, propReviewHref(ref, pr.Number), http.StatusSeeOther)
}

func (s *Server) propVerdictWithdraw(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if err := s.props.WithdrawVerdict(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, pr.Number); err != nil {
		s.propActionFail(w, r, ref, u, pr, err)
		return
	}
	s.setFlash(w, "prop-veredicto-retirado")
	http.Redirect(w, r, propReviewHref(ref, pr.Number), http.StatusSeeOther)
}

func (s *Server) propVerdictDismiss(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.FormValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.props.DismissVerdict(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, pr.Number, id, r.FormValue("motivo"))
	switch {
	case errors.Is(err, proposals.ErrNotFound):
		s.notFound(w, r)
		return
	case err != nil:
		s.propActionFail(w, r, ref, u, pr, err)
		return
	}
	s.setFlash(w, "prop-veredicto-descartado")
	http.Redirect(w, r, propReviewHref(ref, pr.Number), http.StatusSeeOther)
}

// saveReviewSettings guarda las casillas de revisión de «Antes de unir», si cambiaron.
func (s *Server) saveReviewSettings(r *http.Request, ref vbase.ProjectRef, u store.User) error {
	before, err := s.props.ProjectReviewSettings(r.Context(), ref.Project)
	if err != nil {
		return err
	}
	in := proposals.ReviewSettings{Required: r.FormValue("exigir") == "si", DismissOnPush: r.FormValue("caducar") == "si", MinApprovals: before.MinApprovals, AskOwners: r.FormValue("duenos") == "si"}
	if n, err := strconv.Atoi(r.FormValue("vistos")); err == nil && n >= 1 && n <= proposals.MaxMinApprovals {
		in.MinApprovals = n
	}
	if in == before {
		return nil
	}
	return s.props.SaveReviewSettings(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, in)
}
