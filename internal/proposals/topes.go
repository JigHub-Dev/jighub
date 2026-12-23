package proposals

// Topes de lo que cuesta una propuesta: versiones, bytes por versión, ritmo por cuenta y memoria por petición. Están en el
// servicio, así web y API responden igual. Quien no tiene `project.land` tiene topes más bajos. Lo guardado cuenta además en el
// espacio de quien lo sube (espacio.go).

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tope"
)

const (
	// MaxRevisions es cuántas versiones admite una propuesta.
	MaxRevisions = 100
	// MaxStored es lo que puede guardar una versión: los archivos como quedarían y sus diffs.
	MaxStored = 16 << 20
	MaxNote   = 4 << 10
	// Peticiones de propuesta o versión cada attemptWindow, contando las que se rechazan.
	attemptWindow   = 10 * time.Minute
	OutsideAttempts = 30
	MemberAttempts  = 200

	// Versiones guardadas en 24 h por quien puede entrar cambios (quien no puede, según su reputación: community.Quotas).
	MemberProposalsPerDay = 100
	MemberRevisionsPerDay = 500
)

// tooFast es un tope por tiempo: format dice cuál y cuánto, y aquí se añade cuándo vuelve a caber.
func tooFast(retry time.Duration, format string, a ...any) error {
	retry = max(retry, time.Second)
	return &Error{Msg: fmt.Sprintf(format, a...) + " Vuelve a intentarlo dentro de " + tope.Wait(retry) + ".", Retry: retry}
}

// uploader es contra quién cuentan los topes: quien paga el espacio (payerOf: la persona que responde, o la organización).
type uploader struct {
	account                    uuid.UUID
	member, admin              bool
	proposalsDay, revisionsDay int
}

func (s *Service) uploaderOf(ctx context.Context, p store.Project, u store.User) (uploader, error) {
	pay := payerOf(p, u)
	id := pay.org
	if pay.user != nil {
		id = pay.user
	}
	w := uploader{account: *id, admin: u.IsInstanceAdmin && !authz.UnmarkedAdmin(ctx, u.ID), proposalsDay: MemberProposalsPerDay, revisionsDay: MemberRevisionsPerDay}
	w.member = w.admin || s.access != nil && s.access.Can(ctx, authz.ActorOf(u), authz.ProjectLand, authz.ProjectRes(p))
	if !w.member && s.community != nil {
		q, _, err := s.community.QuotasOf(ctx, u)
		if err != nil {
			return w, err
		}
		w.proposalsDay, w.revisionsDay = q.ProposalsPerDay, q.RevisionsPerDay
	}
	return w, nil
}

// revisable dice si la propuesta admite otra versión.
func revisable(cur Proposal) error {
	switch {
	case cur.State != StateOpen:
		return fail("La propuesta #%d ya está %s: no admite versiones nuevas. Lo que falte va en una propuesta nueva.", cur.Number, stateWord(cur.State))
	case cur.PendingApproval != "":
		return fail("La propuesta #%d espera la aprobación de una zona protegida: no admite versiones nuevas hasta que se decida. Para cambiarla antes, retira esa aprobación (en Aprobaciones) y vuelve a subirla.", cur.Number)
	case cur.Rev >= MaxRevisions:
		return tooManyRevisions(cur.Number)
	}
	return nil
}

// countRevision cuenta la petición de una versión nueva. Quien lee de jig para calcularla (poner al día, sugerencia) la llama
// antes de leer y la pasa en Input.who.
func (s *Service) countRevision(ctx context.Context, p store.Project, u store.User, cur Proposal) (*uploader, error) {
	if err := revisable(cur); err != nil {
		return nil, err
	}
	who, err := s.uploaderOf(ctx, p, u)
	if err != nil {
		return nil, err
	}
	return &who, s.attempt(ctx, who)
}

// Admit cuenta una petición de propuesta o versión antes de leer su cuerpo, y lo deja anotado en `in` para que Create y
// AddRevision no la cuenten otra vez.
func (s *Service) Admit(ctx context.Context, p store.Project, u store.User, in *Input) error {
	who, err := s.uploaderOf(ctx, p, u)
	if err != nil {
		return err
	}
	in.who = &who
	return s.attempt(ctx, who)
}

// attempt apunta la petición antes de leer nada de jig y niega la que pasa del ritmo: una que luego se rechaza también cuesta.
func (s *Service) attempt(ctx context.Context, w uploader) error {
	if w.admin {
		return nil
	}
	most := attemptsMost(w.member)
	bounded, cancel := context.WithTimeout(ctx, lockedTimeout) // Create lo pide con la memoria ya apartada
	defer cancel()
	return busyAfter(ctx, bounded, s.inTx(bounded, func(ctx context.Context, q store.Querier) error {
		if err := q.LockProposalLimit(ctx, w.account); err != nil {
			return err
		}
		now := s.now()
		before := pgtype.Timestamptz{Time: now.Add(-attemptWindow), Valid: true}
		if err := q.PruneProposalAttempts(ctx, store.PruneProposalAttemptsParams{Account: w.account, Before: before}); err != nil {
			return err
		}
		times, err := q.ListProposalAttemptTimes(ctx, w.account)
		if err != nil {
			return err
		}
		if len(times) >= most {
			// Vuelve a caber cuando salgan de la ventana las que sobran.
			return tooFast(times[len(times)-most].Time.Add(attemptWindow).Sub(now),
				"Llegaste al máximo de %d peticiones de propuestas o versiones %s (las que se rechazan también cuentan).", most, tope.Every(attemptWindow))
		}
		return q.AddProposalAttempt(ctx, store.AddProposalAttemptParams{Account: w.account, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true}})
	}))
}

// attemptsMost es cuántas peticiones caben cada attemptWindow.
func attemptsMost(member bool) int {
	if member {
		return MemberAttempts
	}
	return OutsideAttempts
}

// revisionTimes es cuándo se guardaron, en las últimas 24 horas, las propuestas nuevas y las versiones que cuentan contra
// account: dentro (outside false) o fuera de donde puede entrar cambios. Del más viejo al más nuevo.
func revisionTimes(ctx context.Context, q store.Querier, account uuid.UUID, outside bool, now time.Time) (proposals, revisions []time.Time, err error) {
	since := pgtype.Timestamptz{Time: now.Add(-24 * time.Hour), Valid: true}
	rows, err := q.ListProposalRevisionsBy(ctx, store.ListProposalRevisionsByParams{Account: account, Outside: outside, Since: since})
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rows {
		revisions = append(revisions, r.CreatedAt.Time)
		if r.Rev == 1 {
			proposals = append(proposals, r.CreatedAt.Time)
		}
	}
	return proposals, revisions, nil
}

// capped pone los topes diarios delante de write, en su misma transacción: dos peticiones a la vez no se quedan con el mismo cupo.
func (s *Service) capped(ctx context.Context, w uploader, isNew bool, write func(ctx context.Context, q store.Querier) error) func(ctx context.Context, q store.Querier) error {
	return func(ctx context.Context, q store.Querier) error {
		if err := s.fits(ctx, q, w, isNew); err != nil {
			return err
		}
		return write(ctx, q)
	}
}

func (s *Service) fits(ctx context.Context, q store.Querier, w uploader, isNew bool) error {
	if w.admin {
		return nil
	}
	if err := q.LockProposalLimit(ctx, w.account); err != nil {
		return err
	}
	const day = 24 * time.Hour
	now := s.now()
	proposals, revisions, err := revisionTimes(ctx, q, w.account, !w.member, now)
	if err != nil {
		return err
	}
	if isNew && len(proposals) >= w.proposalsDay {
		return tooFast(untilRoom(proposals, w.proposalsDay, day, now), "Llegaste al máximo de %d propuestas nuevas en 24 horas (las de tus agentes cuentan).", w.proposalsDay)
	}
	if len(revisions) >= w.revisionsDay {
		return tooFast(untilRoom(revisions, w.revisionsDay, day, now), "Llegaste al máximo de %d versiones de propuestas en 24 horas (las de tus agentes cuentan).", w.revisionsDay)
	}
	return nil
}

// untilRoom es cuánto falta para que quepa otra: cuando salgan de la ventana las que sobran. times va del más viejo al más nuevo
// y tiene al menos most; con most 0 no cabrá nunca y se dice la ventana.
func untilRoom(times []time.Time, most int, window time.Duration, now time.Time) time.Duration {
	if most <= 0 {
		return window
	}
	return times[len(times)-most].Add(window).Sub(now)
}

// budget corta una petición en cuanto lo leído ya no cabe, antes de seguir leyendo.
type budget struct{ next, held int }

func (b *budget) add(t target) error {
	b.next += len(t.next)
	b.held += len(t.next) + len(t.base)
	if most := CurrentLimits().Total; b.next > most {
		return fail("Una propuesta admite hasta %s en total y con lo revisado ya van %s (sobran al menos %s).", size(int64(most)), size(int64(b.next)), size(int64(b.next-most)))
	}
	if most := maxHeld(); b.held > most {
		return fail("Lo que toca una propuesta, entre lo que hay y lo que quedaría, no pasa de %s y esta ya suma %s más: hazla por partes.", size(int64(most)), size(int64(b.held-most)))
	}
	return nil
}
