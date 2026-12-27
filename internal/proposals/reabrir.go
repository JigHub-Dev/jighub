package proposals

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Cerrar y reabrir (DECISIONES, 2026-12-22), como en GitHub. Quien puede unir reabre cualquier propuesta cerrada. Quien la
// propuso (o responde por el agente que la propuso) reabre la suya si la cerró ese mismo lado o si se cerró sola por
// inactividad, y pasa otra vez los controles de proponer: acceso, bloqueos y límites de interacción, cupo y «issue aceptada».
// Las zonas protegidas se aplican como a cualquiera: al subir al tronco y al unir.

// Motivos con los que queda cerrada una propuesta que su autora puede reabrir.
const (
	ReasonAuthor = "author" // la cerró quien la propuso, o quien responde por el agente
	ReasonManual = "manual" // la cerró quien puede unir
	ReasonStale  = "stale"  // se cerró sola por falta de movimiento
)

// Access es la puerta de permisos de jighub (*authz.Authorizer).
type Access interface {
	Can(ctx context.Context, a authz.Actor, act authz.Action, r authz.Resource) bool
	Decide(ctx context.Context, a authz.Actor, act authz.Action, r authz.Resource) (authz.Decision, error)
	ProjectRole(ctx context.Context, a authz.Actor, r authz.Resource) (authz.Role, error)
	Recheck(ctx context.Context, userID *uuid.UUID, act authz.Action, r authz.Resource) error
}

// still repite, ya en la mano un cerrojo que pudo tardar minutos, que quien lo pidió sigue activo y con permiso (authz.Recheck).
func (s *Service) still(ctx context.Context, user uuid.UUID, act authz.Action, r authz.Resource) error {
	if s.access == nil {
		return nil
	}
	err := s.access.Recheck(ctx, &user, act, r)
	if errors.Is(err, authz.ErrRevoked) {
		cause := err
		return decir(func(c context.Context) string { return textos.RevisionPropuestasNoSeCambioNada.T(c, Mensaje(c, cause)) })
	}
	return err
}

// SetAccess conecta los permisos. Sin ellos nadie reabre y nada se prueba sin aprobación.
func (s *Service) SetAccess(a Access) { s.access = a }

// CloseReasonFor es el motivo con que queda cerrada una propuesta si la cierra esa cuenta.
func (s *Service) CloseReasonFor(ctx context.Context, account uuid.UUID, pr Proposal) string {
	if s.ActsForAuthor(ctx, account, pr) {
		return ReasonAuthor
	}
	return ReasonManual
}

// ActsForAuthor dice si la cuenta es quien propuso o la persona que responde por el agente que propuso.
func (s *Service) ActsForAuthor(ctx context.Context, account uuid.UUID, pr Proposal) bool {
	if pr.Author.ID != account && pr.Author.Kind != "agent" {
		return false
	}
	ok, err := approvals.ActsForAuthor(ctx, s.q, account, pr.Author.ID)
	return ok && err == nil
}

// Reopening dice si quien mira puede reabrir una propuesta cerrada y, si no, por qué (con un texto que se le puede enseñar).
type Reopening struct {
	Allowed bool
	Why     string
	why     func(context.Context) string // Why en el idioma de quien lo lee (WhyIn)
}

// WhyIn es Why en el idioma de ctx.
func (r Reopening) WhyIn(ctx context.Context) string {
	if r.why == nil || idioma.Actual(ctx) == idioma.ES {
		return r.Why
	}
	return r.why(ctx)
}

// Reopening aplica la regla de reapertura. Es la única: la web decide con ella qué enseña y Reopen la vuelve a aplicar.
func (s *Service) Reopening(ctx context.Context, p store.Project, actor authz.Actor, pr Proposal) (Reopening, error) {
	no := func(why *Error) (Reopening, error) { return Reopening{Why: why.Msg, why: why.Dicho}, nil }
	if pr.State != StateClosed {
		return no(diTexto(textos.RevisionPropuestasSoloCerradas))
	}
	if err := s.TakesNew(ctx, p); err != nil {
		return no(passOn(err))
	}
	if s.access == nil {
		return Reopening{}, errors.New("proposals: faltan los permisos (SetAccess)") // idioma: no (interno)
	}
	// Al borrarse la cuenta se borró lo que traía: reabrirla uniría otra cosa.
	if who, err := s.q.GetUser(ctx, pr.Author.ID); err == nil && who.DeletedAt.Valid {
		return no(diTexto(textos.RevisionPropuestasCuentaBorrada))
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Reopening{}, err
	}
	if rev, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(pr.Rev)}); err != nil {
		return Reopening{}, err
	} else if rev.Files == 0 {
		return no(diTexto(textos.RevisionPropuestasContenidoBorrado))
	}
	res := authz.ProjectRes(p)
	if pr.CloseReason == ReasonSpam && (actor.Kind == "agent" || !s.access.Can(ctx, actor, authz.ProjectSettings, res)) {
		return no(diTexto(textos.RevisionPropuestasCerradaComoSpam))
	}
	if s.access.Can(ctx, actor, authz.ProjectLand, res) {
		return Reopening{Allowed: true}, nil
	}
	if !s.ActsForAuthor(ctx, actor.ID, pr) {
		return no(diTexto(textos.RevisionPropuestasSoloAutoraOQuienUne))
	}
	if lock, err := s.conv.LockOf(ctx, Subject(s.cp(ctx, p), pr.Number)); err != nil {
		return Reopening{}, err
	} else if lock != nil {
		return no(&Error{Msg: ErrModerated.Error(), Dicho: textos.RevisionPropuestasConversacionBloqueada.T})
	}
	if pr.CloseReason != ReasonAuthor && pr.CloseReason != ReasonStale {
		return no(diTexto(textos.RevisionPropuestasLaCerroQuienUne))
	}
	mayPropose := func(a authz.Actor) bool {
		return s.access.Can(ctx, a, authz.ProjectRead, res) && s.access.Can(ctx, a, authz.ProjectPropose, res)
	}
	if !mayPropose(actor) {
		return no(diTexto(textos.RevisionPropuestasYaNoPuedesProponer))
	}
	author, err := s.q.GetUser(ctx, pr.Author.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return no(diTexto(textos.RevisionPropuestasCuentaNoExiste))
	}
	if err != nil {
		return Reopening{}, err
	}
	if author.ID != actor.ID && !mayPropose(authz.ActorOf(author)) {
		return no(diTexto1(textos.RevisionPropuestasAutoraSinAcceso, author.Handle))
	}
	if err := s.checkPolicy(ctx, p, author); err != nil {
		if IsUserError(err) {
			return no(passOn(err))
		}
		return Reopening{}, err
	}
	if s.community != nil {
		// El texto guardado, no lo que ve un visitante: una descripción oculta seguía nombrando su issue. Solo se comprueba, no se enseña.
		sub := Subject(s.cp(ctx, p), pr.Number)
		body, err := s.q.GetDescriptionBody(ctx, store.GetDescriptionBodyParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Reopening{}, err
		}
		if err := s.community.CheckProposalIssue(ctx, p, author, pr.Title+"\n"+body); err != nil {
			if community.IsUser(err) {
				return no(passOn(err))
			}
			return Reopening{}, err
		}
	}
	return Reopening{Allowed: true}, nil
}

// Reopen vuelve a abrir una propuesta cerrada (no una unida), si Reopening deja.
func (s *Service) Reopen(ctx context.Context, p store.Project, actor authz.Actor, number int) error {
	if err := s.TakesNew(ctx, p); err != nil {
		return err
	}
	if err := s.braked(ctx, p, actor.ID, actor.Kind); err != nil {
		return err
	}
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	r, err := s.Reopening(ctx, p, actor, pr)
	if err != nil {
		return err
	}
	if !r.Allowed {
		return &Error{Msg: r.Why, Dicho: r.why}
	}
	u, err := s.q.GetUser(ctx, actor.ID)
	if err != nil {
		return err
	}
	// Quien no puede unir vuelve a ocupar cupo: se cuenta otra vez al guardar, con el candado de la cuenta, como al crear.
	// Lo que lee del pool se pide antes de abrir la transacción.
	capped := !s.access.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
	var author store.User
	var who uploader
	var most openLimit
	if capped {
		if author, err = s.q.GetUser(ctx, pr.Author.ID); err != nil {
			return err
		}
		if who, err = s.uploaderOf(ctx, p, author); err != nil {
			return err
		}
		most = s.openCap(ctx, p, author)
	}
	err = s.inTx(ctx, func(ctx context.Context, q store.Querier) error {
		if capped {
			if err := q.LockProposalLimit(ctx, who.account); err != nil {
				return err
			}
			if err := s.openFits(ctx, q, p, author, most); err != nil {
				return err
			}
		}
		_, err := q.ReopenProposal(ctx, store.ReopenProposalParams{ProjectID: p.ID, Number: int32(number)})
		if errors.Is(err, pgx.ErrNoRows) {
			return diTexto(textos.RevisionPropuestasSoloCerradas)
		}
		return err
	})
	if err != nil {
		return err
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), convActor(u), "proposal_reopened", nil)
	if pr.CloseReason == ReasonSpam {
		s.unmarkSpam(ctx, p, number)
	}
	s.forgetAuto(ctx, pr.ID) // una unión pedida antes de cerrarla no revive con ella
	// Jig no reabre un tronco cerrado: la propuesta reabierta sube sus cambios a uno nuevo (`propuesta/N-r2`).
	s.kickTrunk(ctx, p, u, number, true)
	if s.OnOpened != nil {
		s.OnOpened(ctx, p, number)
	}
	return nil
}
