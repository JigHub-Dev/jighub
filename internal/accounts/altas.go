package accounts

// El cupo diario de proyectos por persona (JIGHUB_PROJECTS_PER_DAY). Cuenta cada vez que se le pide a jig que escriba un proyecto
// (crear, importar y con él migrar, derivar) y el registro por la API de uno que ya estaba. Borrar no devuelve el cupo: cada borrado
// deja en jig un respaldo que no cuenta en el espacio, y crear y borrar en bucle llenaría el disco.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// dailyWindow es «un día»: las últimas 24 horas, no el día del calendario de nadie.
const dailyWindow = 24 * time.Hour

// DailyLimit es el cupo. Un *DailyLimit nil, o con PerDay 0, no limita. La administración de la instalación está exenta.
type DailyLimit struct {
	Pool   *pgxpool.Pool
	PerDay int
	Now    func() time.Time // nil: time.Now
}

func (l *DailyLimit) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// subject es contra quién cuenta lo que hace by. false: no tiene cupo.
func (l *DailyLimit) subject(ctx context.Context, by uuid.UUID) (uuid.UUID, bool, error) {
	if l == nil || l.PerDay <= 0 || by == uuid.Nil {
		return uuid.Nil, false, nil
	}
	return quotaSubject(ctx, store.New(l.Pool), by)
}

// quotaSubject es la cuenta contra la que cuentan los cupos de by: un agente, contra quien responde por él. false: está exenta
// (la administración de la instalación).
func quotaSubject(ctx context.Context, q store.Querier, by uuid.UUID) (uuid.UUID, bool, error) {
	u, err := q.GetUser(ctx, by)
	if err != nil {
		return uuid.Nil, false, err
	}
	if u.Kind == "agent" {
		switch {
		case u.ResponsibleUserID != nil:
			if u, err = q.GetUser(ctx, *u.ResponsibleUserID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return uuid.Nil, false, err
			}
		case u.ResponsibleOrgID != nil:
			return *u.ResponsibleOrgID, true, nil
		}
	}
	return u.ID, !u.IsInstanceAdmin || authz.UnmarkedAdmin(ctx, u.ID), nil
}

// Check dice, sin gastar nada, si by ya llegó a su cupo. Es el aviso temprano: quien decide es Spend.
func (l *DailyLimit) Check(ctx context.Context, by uuid.UUID) error {
	return l.apply(ctx, by, uuid.Nil)
}

// Left es cuántas altas le quedan a by en la ventana de 24 horas, sin gastar ninguna. false: no tiene cupo.
func (l *DailyLimit) Left(ctx context.Context, by uuid.UUID) (int, bool, error) {
	subject, limited, err := l.subject(ctx, by)
	if err != nil || !limited {
		return 0, false, err
	}
	times, err := store.New(l.Pool).ListCreationTimes(ctx, store.ListCreationTimesParams{Subject: subject,
		Since: pgtype.Timestamptz{Time: l.now().Add(-dailyWindow), Valid: true}})
	if err != nil {
		return 0, false, err
	}
	return max(0, l.PerDay-len(times)), true, nil
}

// Spend gasta una plaza del cupo de by para el proyecto ref (el id de su reserva o de su importación): repetirlo con el mismo ref,
// como un reintento, no gasta otra. Devuelve un *Error KindRate si no queda.
func (l *DailyLimit) Spend(ctx context.Context, by, ref uuid.UUID) error {
	return l.apply(ctx, by, ref)
}

// Refund devuelve la plaza de ref: solo cuando es seguro que jig no escribió nada.
func (l *DailyLimit) Refund(ctx context.Context, ref uuid.UUID) error {
	if l == nil || l.PerDay <= 0 {
		return nil
	}
	return store.New(l.Pool).DropCreation(context.WithoutCancel(ctx), ref)
}

func (l *DailyLimit) apply(ctx context.Context, by, ref uuid.UUID) error {
	subject, limited, err := l.subject(ctx, by)
	if err != nil || !limited {
		return err
	}
	tx, err := l.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(tx)
	if err := q.LockCreations(ctx, subject); err != nil {
		return err
	}
	now := l.now()
	since := pgtype.Timestamptz{Time: now.Add(-dailyWindow), Valid: true}
	if err := q.PruneCreations(ctx, store.PruneCreationsParams{Subject: subject, Before: since}); err != nil {
		return err
	}
	if ref != uuid.Nil {
		if done, err := q.CreationExists(ctx, ref); err != nil || done {
			return err
		}
	}
	times, err := q.ListCreationTimes(ctx, store.ListCreationTimesParams{Subject: subject, Since: since})
	if err != nil {
		return err
	}
	if len(times) >= l.PerDay {
		// Vuelve a caber cuando salgan de la ventana las que sobran.
		return tooMany(l.PerDay, times[len(times)-l.PerDay].Time.Add(dailyWindow), now)
	}
	if ref == uuid.Nil {
		return nil
	}
	if err := q.AddCreation(ctx, store.AddCreationParams{Ref: ref, Subject: subject, CreatedAt: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// waitFor es cuánto falta para retry y a qué hora UTC, hacia arriba: pasado ese rato ya cabe.
func waitFor(retry, now time.Time) (in, at string) {
	mins := int((retry.Sub(now) + time.Minute - 1) / time.Minute)
	in = fmt.Sprintf("%d min", mins)
	if mins >= 60 {
		in = fmt.Sprintf("%d h %d min", mins/60, mins%60)
	}
	return in, retry.Add(time.Minute - 1).Truncate(time.Minute).UTC().Format("15:04")
}

// dayLimit es el aviso de un tope de 24 horas: oldest es lo más viejo que cuenta; cuando salga de la ventana vuelve a caber.
// El mensaje sale en español; dayLimitVisto lo da en el idioma de quien lo ve.
func dayLimit(oldest, now time.Time, format string, a ...any) error {
	msg := fmt.Sprintf(format, a...)
	e := dayLimitVisto(oldest, now, func(context.Context) string { return msg })
	e.ver, e.texto = nil, nil
	return e
}

func dayLimitVisto(oldest, now time.Time, what func(context.Context) string) *Error {
	retry := oldest.Add(dailyWindow)
	in, at := waitFor(retry, now)
	e := errVisto(KindRate, func(ctx context.Context) string { return what(ctx) + " " + textos.OrgAErrRetryIn.T(ctx, in, at) })
	e.Retry = max(retry.Sub(now), time.Second)
	return e
}

func tooMany(limit int, retry, now time.Time) error {
	in, at := waitFor(retry, now)
	e := errVisto(KindRate, func(ctx context.Context) string { return textos.OrgAErrProjectsPerDay.T(ctx, limit, in, at) })
	e.Retry = retry.Sub(now)
	return e
}
