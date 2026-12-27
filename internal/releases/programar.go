package releases

// Publicar un borrador a una hora. Aquí se guarda cuándo y con qué se pidió; quién puede publicar en ese momento lo comprueba la
// capa web (web/versiones_programar.go), la misma que al publicar a mano, y el reloj la llama cada minuto.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// MaxScheduleAhead es lo más lejos que se programa una publicación.
const MaxScheduleAhead = 366 * 24 * time.Hour

// ScheduledWith es con qué se pide: la cuenta y, si vino con uno, el token o la sesión, para volver a comprobarlos a la hora.
type ScheduledWith struct {
	By             uuid.UUID
	Token, Session *uuid.UUID
	// CloseMilestone: al publicarse, cerrar además el hito que se llama como la etiqueta.
	CloseMilestone bool
}

// Due es un borrador cuya hora llegó.
type Due struct {
	ProjectID uuid.UUID
	ID        uuid.UUID
	Tag       string
	At        time.Time
	With      ScheduledWith
}

// Schedule deja el borrador tag para que se publique solo en at. Volver a pedirlo cambia la hora.
func (s *Service) Schedule(ctx context.Context, p store.Project, who trunks.Actor, tag string, at, now time.Time, with ScheduledWith) (Release, error) {
	defer s.lockTag(p.ID, tag)()
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil {
		return Release{}, err
	}
	switch {
	case !rel.Draft:
		return Release{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaEYaPublicada.T(ctx, tag) })
	case !at.After(now):
		return Release{}, textos.EntregaAConTexto(bad(campoerr.Dato{Field: "publish_at", Expected: "una hora futura en UTC"}, // idioma: no (detalle de la API)
			"%s", textos.EntregaEHoraPasada.En(idioma.ES)), textos.EntregaEHoraPasada)
	case at.Sub(now) > MaxScheduleAhead:
		return Release{}, textos.EntregaAConTexto(bad(campoerr.Dato{Field: "publish_at", Expected: "como mucho a un año"}, // idioma: no (detalle de la API)
			"%s", textos.EntregaEUnAnoMaximo.En(idioma.ES)), textos.EntregaEUnAnoMaximo)
	}
	// Un nombre protegido lo programa quien podría publicarlo.
	if err := s.guardName(ctx, p, who, rel.Tag); err != nil {
		return Release{}, err
	}
	row, err := s.q.ScheduleRelease(ctx, store.ScheduleReleaseParams{ID: rel.ID, PublishAt: pgtype.Timestamptz{Time: at.UTC(), Valid: true},
		PublishBy: with.By, PublishToken: with.Token, PublishSession: with.Session,
		PublishCloseMilestone: with.CloseMilestone})
	if errors.Is(err, pgx.ErrNoRows) {
		return Release{}, ErrNotFound
	}
	if err != nil {
		return Release{}, err
	}
	return fromRow(row), nil
}

// Unschedule cancela la publicación programada de un borrador (o borra el aviso de que no salió).
func (s *Service) Unschedule(ctx context.Context, p store.Project, who trunks.Actor, tag string) (Release, error) {
	defer s.lockTag(p.ID, tag)() // no cancela lo que se está publicando
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil {
		return Release{}, err
	}
	switch {
	case !rel.Draft:
		return Release{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaEYaPublicada.T(ctx, tag) })
	case rel.PublishAt.IsZero() && rel.PublishError == "":
		return Release{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaESinProgramar.T(ctx, tag) })
	}
	if err := s.guardName(ctx, p, who, rel.Tag); err != nil {
		return Release{}, err
	}
	row, err := s.q.UnscheduleRelease(ctx, rel.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Release{}, ErrNotFound
	}
	if err != nil {
		return Release{}, err
	}
	return fromRow(row), nil
}

// DueReleases son los borradores de cualquier proyecto cuya hora llegó, los más atrasados primero.
func (s *Service) DueReleases(ctx context.Context, now time.Time) ([]Due, error) {
	rows, err := s.q.ListDueReleases(ctx, pgtype.Timestamptz{Time: now, Valid: true})
	if err != nil {
		return nil, err
	}
	var out []Due
	for _, r := range rows {
		d := Due{ProjectID: r.ProjectID, ID: r.ID, Tag: r.Tag, At: r.PublishAt.Time, With: ScheduledWith{Token: r.PublishToken, Session: r.PublishSession}}
		if r.PublishBy != nil {
			d.With.By = *r.PublishBy
		}
		out = append(out, d)
	}
	return out, nil
}

// PublishDue publica d si sigue programado para esa hora; false si se canceló, se cambió o ya estaba publicado.
func (s *Service) PublishDue(ctx context.Context, p store.Project, cp conv.Project, who trunks.Actor, d Due) (Release, bool, error) {
	defer s.lockTag(p.ID, d.Tag)()
	rel, err := s.Get(ctx, p.ID, d.Tag)
	if errors.Is(err, ErrNotFound) {
		return Release{}, false, nil
	}
	if err != nil {
		return Release{}, false, err
	}
	if rel.ID != d.ID || !rel.Draft || !rel.PublishAt.Equal(d.At) {
		return Release{}, false, nil
	}
	out, err := s.publish(ctx, p, cp, who, rel, nil)
	out.CloseMilestone = err == nil && rel.CloseMilestone // lo que se pidió al programarla: lo cierra quien llama
	return out, err == nil, err
}

// GiveUp quita la hora de d y deja dicho por qué no se publicó.
func (s *Service) GiveUp(ctx context.Context, d Due, why string) error {
	_, err := s.q.GiveUpScheduledRelease(ctx, store.GiveUpScheduledReleaseParams{ID: d.ID, PublishAt: pgtype.Timestamptz{Time: d.At, Valid: true}, Why: why})
	return err
}
