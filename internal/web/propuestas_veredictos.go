package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Revisar una propuesta (docs/diseno/REVISAR-PROPUESTAS.md). Quién puede opinar, retirar y descartar lo decide internal/proposals.

// PropRevision es la revisión de una propuesta en su página.
type PropRevision struct {
	State       proposals.ReviewState
	CanReview   bool // puede dejar un veredicto
	OnlyComment bool // es suya: solo comentar
	NoApprove   bool // puso algo en ella: sin visto bueno
	CanDismiss  bool
	Pending     int // comentarios pendientes de quien mira: salen con su revisión
	// Lo que se acaba de intentar enviar y no se guardó, para no perderlo.
	Verdict, Body string
}

func approvalsText(n int) string {
	if n == 1 {
		return "Visto bueno"
	}
	return strconv.Itoa(n) + " vistos buenos"
}

// propReviewVM carga la revisión para quien mira.
func (s *Server) propReviewVM(ctx context.Context, ref ProjectRef, u *store.User, vm *PropVM, member bool) error {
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
	vm.Rev.OnlyComment, vm.Rev.NoApprove, err = s.props.ReviewRelation(ctx, ref.Project, *u, vm.P)
	return err
}

func propReviewHref(ref ProjectRef, number int) string {
	return ref.Base() + "/propuestas/" + strconv.Itoa(number) + "#revision"
}

func (s *Server) propVerdict(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	version, _ := strconv.Atoi(r.FormValue("version"))
	verdict, body := r.FormValue("veredicto"), r.FormValue("texto")
	_, err := s.props.SubmitVerdict(audit.WithIP(r.Context(), clientIP(r)), ref.Project, u, pr.Number,
		proposals.VerdictInput{Version: version, Verdict: verdict, Body: body, Actor: reopenActor(r.Context(), &u)})
	if err != nil {
		keep := func(vm *PropVM) { vm.Rev.Verdict, vm.Rev.Body = verdict, body }
		var moved *proposals.ErrVersionChanged
		switch {
		case errors.As(err, &moved), proposals.IsUserError(err), community.IsUser(err),
			errors.Is(err, conv.ErrLocked), errors.Is(err, conv.ErrEmpty), errors.Is(err, conv.ErrTooLong):
			if now, ok := s.propLoad(w, r, ref); ok {
				s.propPage(w, r, ref, &u, now, "resumen", err.Error(), limitStatus(w, r, err, statusRejected), keep)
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

func (s *Server) propVerdictWithdraw(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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

func (s *Server) propVerdictDismiss(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
func (s *Server) saveReviewSettings(r *http.Request, ref ProjectRef, u store.User) error {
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
