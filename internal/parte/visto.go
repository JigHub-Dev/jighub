package parte

// Hasta dónde miró cada cual. Solo lo cambia quien lo pide (un botón, `POST …/seen`): leer el parte no mueve nada, así que
// recargar o que lo lea un guion no se lleva lo que la persona no vio.

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

func scope(project *uuid.UUID) string {
	if project == nil {
		return ""
	}
	return project.String()
}

// Seen es hasta dónde marcó user el parte; cero si nunca. project nil es el de todos sus proyectos; el de uno cuenta también lo
// marcado en el de todos.
func Seen(ctx context.Context, q store.Querier, user uuid.UUID, project *uuid.UUID) (time.Time, error) {
	raw, err := q.ReportSeen(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	marks := map[string]string{}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &marks); err != nil {
			return time.Time{}, err
		}
	}
	best, _ := parseTime(marks[""])
	if project != nil {
		if t, ok := parseTime(marks[scope(project)]); ok && t.After(best) {
			best = t
		}
	}
	return best, nil
}

// MarkSeen anota que user vio el parte hasta at.
func MarkSeen(ctx context.Context, q store.Querier, user uuid.UUID, project *uuid.UUID, at time.Time) error {
	if now := time.Now(); at.IsZero() || at.After(now) {
		at = now
	}
	return q.ReportSeenSet(ctx, store.ReportSeenSetParams{UserID: user, Scope: scope(project), Mark: at.UTC().Format(time.RFC3339)})
}
