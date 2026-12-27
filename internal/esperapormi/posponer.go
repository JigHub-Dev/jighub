package esperapormi

// «Dejar para después»: la cosa sale de la lista y de las cuentas hasta la hora dicha, y sigue contada aparte (`Snoozed`,
// `SnoozedStopped`). No cambia quién puede contestarla ni lo que pasa si nadie contesta. Vuelve antes si empieza a tener a
// alguien parado y, una pregunta, una hora antes de caducar.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/porrevisar"
	"jighub/internal/store"
)

var (
	// ErrNotWaiting: esa referencia no está entre lo que espera por quien pide.
	ErrNotWaiting = errors.New("esperapormi: eso no está esperando por ti") // idioma: no: quien llama pone su texto
	// ErrNotPerson: dejar para después es de una persona; un agente no le esconde nada a la suya.
	ErrNotPerson = errors.New("esperapormi: solo una persona deja cosas para después") // idioma: no: quien llama pone su texto
)

// stable nombra una cosa sin depender de cómo se llamen hoy su organización y su proyecto.
func stable(it porrevisar.Item) string {
	return subject(it) + ":" + it.Project.String() + ":" + key(it)
}

// back dice si algo pospuesto vuelve ya, aunque no haya llegado su hora.
func back(e entry, stoppedThen bool, now time.Time) bool {
	if e.stopped && !stoppedThen {
		return true
	}
	return e.it.Kind == porrevisar.KindQuestion && !e.it.More().Expires.IsZero() && e.it.More().Expires.Sub(now) < time.Hour
}

// split aparta de list lo que actor dejó para después.
func split(list []entry, rows []store.ListWaitingSnoozesRow) (live, snoozed []entry) {
	if len(rows) == 0 {
		return list, nil
	}
	later := make(map[string]store.ListWaitingSnoozesRow, len(rows))
	for _, r := range rows {
		later[r.Thing] = r
	}
	now := time.Now()
	for _, e := range list {
		if r, ok := later[stable(e.it)]; ok && !back(e, r.Stopped, now) {
			e.until = r.Until.Time
			snoozed = append(snoozed, e)
			continue
		}
		live = append(live, e)
	}
	return live, snoozed
}

// Snooze deja para después, hasta until, la cosa de referencia ref (Thing.Ref); con until cero la trae de vuelta. Solo vale
// sobre lo que hoy espera por actor entre los proyectos `visible`.
func (s Service) Snooze(ctx context.Context, actor authz.Actor, visible []store.Project, ref string, until time.Time) error {
	if !actor.IsHuman() {
		return ErrNotPerson
	}
	s, err := s.batched(ctx, actor, visible)
	if err != nil {
		return err
	}
	set, err := s.gather(ctx, actor, visible, uuid.Nil)
	if err != nil {
		return err
	}
	orgs := map[uuid.UUID]string{}
	for _, e := range slices.Concat(set.live, set.snoozed) {
		if !strings.HasPrefix(ref, subject(e.it)+":") || !strings.HasSuffix(ref, ":"+key(e.it)) {
			continue
		}
		org, project := "", ""
		if p, ok := set.byID[e.it.Project]; ok {
			if org, err = s.orgSlug(ctx, orgs, p.OrgID); err != nil {
				return err
			}
			project = p.Slug
		}
		if ref != subject(e.it)+":"+org+"/"+project+":"+key(e.it) {
			continue
		}
		if until.IsZero() {
			err = s.Q.DeleteWaitingSnooze(ctx, store.DeleteWaitingSnoozeParams{UserID: actor.ID, Thing: stable(e.it)})
		} else {
			err = s.Q.PutWaitingSnooze(ctx, store.PutWaitingSnoozeParams{UserID: actor.ID, Thing: stable(e.it),
				Until: pgtype.Timestamptz{Time: until, Valid: true}, Stopped: e.stopped})
		}
		if err != nil {
			return err
		}
		s.Cache.Forget(actor.ID)
		return s.Q.PruneWaitingSnoozes(ctx, actor.ID)
	}
	return ErrNotWaiting
}
