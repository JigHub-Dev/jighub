package visitas

// «Qué cambió en el tronco desde tu última visita». La visita se apunta en la misma tabla que las de las conversaciones (asunto
// «trunk», sin clave) y lo nuevo sale del índice del tronco principal: no se pregunta a jig.

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

const (
	trunkSubject = "trunk"
	// TrunkScan es cuántos cambios, desde la punta, se miran como mucho.
	TrunkScan = 200
)

// Trunk es lo nuevo del tronco principal desde Since.
type Trunk struct {
	Since time.Time          // cero: nunca se visitó
	Rows  []store.TrunkIndex // del más reciente al más antiguo
	More  bool               // hay más de TrunkScan: Rows son solo los últimos
}

// VisitTrunk apunta que user está viendo el tronco y devuelve lo nuevo. Como en las conversaciones, «la última visita» no se
// mueve hasta pasada media hora sin volver: recargar enseña lo mismo. handle es su nombre: lo que entró él no es novedad.
func (s *Service) VisitTrunk(ctx context.Context, project, user uuid.UUID, handle string) (Trunk, error) {
	since, err := s.q.TouchConvVisit(ctx, store.TouchConvVisitParams{UserID: user, ProjectID: project, SubjectKind: trunkSubject, SubjectKey: ""})
	if err != nil {
		return Trunk{}, err
	}
	return s.trunkSince(ctx, project, since.Time, handle)
}

// PeekTrunk es lo mismo sin apuntar la visita.
func (s *Service) PeekTrunk(ctx context.Context, project, user uuid.UUID, handle string) (Trunk, error) {
	seen, err := s.q.GetConvVisit(ctx, store.GetConvVisitParams{UserID: user, ProjectID: project, SubjectKind: trunkSubject, SubjectKey: ""})
	if errors.Is(err, pgx.ErrNoRows) {
		return Trunk{}, nil
	} else if err != nil {
		return Trunk{}, err
	}
	return s.trunkSince(ctx, project, seen.Time, handle)
}

// MarkTrunk da por visto el tronco hasta ahora.
func (s *Service) MarkTrunk(ctx context.Context, project, user uuid.UUID) error {
	return s.q.MarkConvVisit(ctx, store.MarkConvVisitParams{UserID: user, ProjectID: project, SubjectKind: trunkSubject, SubjectKey: ""})
}

func (s *Service) trunkSince(ctx context.Context, project uuid.UUID, since time.Time, handle string) (Trunk, error) {
	rows, err := s.q.ListTrunk(ctx, store.ListTrunkParams{ProjectID: project, Tx: math.MaxInt64, Limit: TrunkScan + 1})
	if err != nil {
		return Trunk{}, err
	}
	out := Trunk{Since: since}
	out.Rows, out.More = newSince(rows, since, handle)
	return out, nil
}

// newSince deja de rows (del más reciente al más antiguo, hasta TrunkScan+1) los posteriores a since que no entró handle. La
// historia traída de otro sitio no es novedad.
func newSince(rows []store.TrunkIndex, since time.Time, handle string) (out []store.TrunkIndex, more bool) {
	for i, r := range rows {
		if r.Kind == "import" || !r.LandedAt.Valid || !r.LandedAt.Time.After(since) {
			continue
		}
		if i >= TrunkScan {
			return out, true
		}
		if handle != "" && strings.EqualFold(r.Agent, handle) {
			continue
		}
		out = append(out, r)
	}
	return out, false
}
