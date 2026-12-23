package boards

// Informes de estado de un tablero (docs/diseno/INFORMES-DE-TABLERO.md): quien lo lleva dice cómo va (en plazo, en riesgo…),
// con un texto y, si quiere, las fechas. Se leen con el tablero y los publica quien puede cambiarlo. No se editan: se publica
// otro.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Estados de un informe.
const (
	StatusOnTrack  = "on_track"
	StatusAtRisk   = "at_risk"
	StatusOffTrack = "off_track"
	StatusComplete = "complete"
	StatusInactive = "inactive"
)

// Statuses son los estados en el orden en que se ofrecen.
var Statuses = []string{StatusOnTrack, StatusAtRisk, StatusOffTrack, StatusComplete, StatusInactive}

var statusLabels = map[string]string{
	StatusOnTrack: "En plazo", StatusAtRisk: "En riesgo", StatusOffTrack: "Atrasado", StatusComplete: "Terminado", StatusInactive: "Parado",
}

// StatusLabel es el estado en palabras.
func StatusLabel(s string) string { return statusLabels[s] }

const (
	// MaxStatusBody es el largo máximo del texto, en caracteres.
	MaxStatusBody = 4000
	// MaxStatusList es cuántos informes se leen de una vez, los más nuevos.
	MaxStatusList = 50
)

var (
	ErrStatusValue = errors.New("estado desconocido: on_track, at_risk, off_track, complete o inactive")
	ErrStatusBody  = errors.New("el informe admite hasta 4000 caracteres")
	ErrStatusDates = errors.New("las fechas van como AAAA-MM-DD y el inicio no puede ser después del final")
	ErrUpdate      = errors.New("no existe ese informe en este tablero")
)

// StatusInput es lo que se publica. Las fechas son AAAA-MM-DD o vacías.
type StatusInput struct {
	Status   string
	Body     string
	StartsOn string
	TargetOn string
}

// StatusUpdate es un informe publicado.
type StatusUpdate struct {
	ID         uuid.UUID
	Status     string
	Body       string
	StartsOn   *time.Time
	TargetOn   *time.Time
	Author     string
	AuthorKind string
	CreatedAt  time.Time
}

// cleanStatus valida y recorta lo que se publica.
func cleanStatus(in StatusInput) (body string, starts, target pgtype.Date, err error) {
	if statusLabels[in.Status] == "" {
		return "", starts, target, ErrStatusValue
	}
	body = strings.TrimSpace(strings.ReplaceAll(in.Body, "\r\n", "\n"))
	if len([]rune(body)) > MaxStatusBody {
		return "", starts, target, ErrStatusBody
	}
	day := func(s string) (pgtype.Date, error) {
		if s = strings.TrimSpace(s); s == "" {
			return pgtype.Date{}, nil
		}
		t, err := time.Parse(time.DateOnly, s)
		if err != nil {
			return pgtype.Date{}, ErrStatusDates
		}
		return pgtype.Date{Time: t, Valid: true}, nil
	}
	if starts, err = day(in.StartsOn); err != nil {
		return "", starts, target, err
	}
	if target, err = day(in.TargetOn); err != nil {
		return "", starts, target, err
	}
	if starts.Valid && target.Valid && target.Time.Before(starts.Time) {
		return "", starts, target, ErrStatusDates
	}
	return body, starts, target, nil
}

func dayPtr(d pgtype.Date) *time.Time {
	if !d.Valid {
		return nil
	}
	t := d.Time
	return &t
}

// PostStatus publica un informe. Un tablero cerrado no cambia. Quien llama ya comprobó que puede cambiar el tablero.
func (s *Service) PostStatus(ctx context.Context, b Board, actor conv.Actor, in StatusInput) (StatusUpdate, error) {
	if err := s.open(b); err != nil {
		return StatusUpdate{}, err
	}
	body, starts, target, err := cleanStatus(in)
	if err != nil {
		return StatusUpdate{}, err
	}
	if actor.UserID == nil {
		return StatusUpdate{}, ErrNotFound
	}
	out := StatusUpdate{Status: in.Status, Body: body, StartsOn: dayPtr(starts), TargetOn: dayPtr(target), Author: actor.Name, AuthorKind: actor.Kind}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := s.charge(ctx, q, actor, len(body)+1); err != nil {
			return err
		}
		row, err := q.InsertBoardStatusUpdate(ctx, store.InsertBoardStatusUpdateParams{BoardID: b.ID, Status: in.Status, Body: body,
			StartsOn: starts, TargetOn: target, AuthorID: *actor.UserID})
		if err != nil {
			return err
		}
		out.ID, out.CreatedAt = row.ID, row.CreatedAt.Time
		return nil
	})
	if err != nil {
		return StatusUpdate{}, err
	}
	s.touch(ctx, b)
	return out, nil
}

// StatusUpdates son los informes de un tablero, el más nuevo primero. n de 1 a MaxStatusList+1 (con uno de más se sabe si quedan). Quien llama ya comprobó que
// puede leer el tablero.
func (s *Service) StatusUpdates(ctx context.Context, b Board, n int) ([]StatusUpdate, error) {
	return s.StatusUpdatesBefore(ctx, b, n, time.Time{}, uuid.Nil)
}

// StatusUpdatesBefore es StatusUpdates desde donde se quedó la página anterior: los que van detrás de (at, id). Con at cero,
// desde el más nuevo.
func (s *Service) StatusUpdatesBefore(ctx context.Context, b Board, n int, at time.Time, id uuid.UUID) ([]StatusUpdate, error) {
	if n < 1 || n > MaxStatusList+1 { // uno de más dice si quedan
		n = MaxStatusList
	}
	arg := store.ListBoardStatusUpdatesParams{BoardID: b.ID, MaxRows: int32(n)}
	if !at.IsZero() {
		arg.BeforeAt, arg.BeforeID = pgtype.Timestamptz{Time: at, Valid: true}, &id
	}
	rows, err := s.q.ListBoardStatusUpdates(ctx, arg)
	if err != nil {
		return nil, err
	}
	out := make([]StatusUpdate, 0, len(rows))
	for _, r := range rows {
		out = append(out, StatusUpdate{ID: r.ID, Status: r.Status, Body: r.Body, StartsOn: dayPtr(r.StartsOn), TargetOn: dayPtr(r.TargetOn),
			Author: r.Handle, AuthorKind: r.Kind, CreatedAt: r.CreatedAt.Time})
	}
	return out, nil
}

// DeleteStatus borra un informe. Quien llama ya comprobó que puede cambiar el tablero y que es una persona.
func (s *Service) DeleteStatus(ctx context.Context, b Board, id uuid.UUID) error {
	if err := s.open(b); err != nil {
		return err
	}
	n, err := s.q.DeleteBoardStatusUpdate(ctx, store.DeleteBoardStatusUpdateParams{BoardID: b.ID, ID: id})
	if err == nil && n == 0 {
		return ErrUpdate
	}
	if err == nil {
		s.touch(ctx, b)
	}
	return err
}
