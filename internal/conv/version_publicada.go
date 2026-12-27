package conv

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ReleaseKind es el sujeto de una versión publicada; su clave es la etiqueta, que ya no se mueve ni se reutiliza. Solo sirve
// para sus reacciones: cuelgan de una descripción vacía, como las de un cambio. Lo que se habla va en su discusión.
const ReleaseKind = "release"

// ErrReleaseText es lo que responde un camino genérico de edición ante la descripción de una versión.
var ErrReleaseText = idioma.NuevoError(textos.IssuesDConvNotasVersion)

func releaseKind() Kind {
	published := func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (store.Release, error) {
		r, err := q.GetRelease(ctx, store.GetReleaseParams{ProjectID: projectID, Lower: key})
		if err == nil && r.State != "published" {
			return store.Release{}, pgx.ErrNoRows
		}
		return r, err
	}
	return Kind{
		Name:  ReleaseKind,
		Label: "versión",
		Ref:   func(key string) string { return "la versión " + key },
		Path:  func(key string) string { return "/versiones/" + key },
		Exists: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (bool, error) {
			_, err := published(ctx, q, projectID, key)
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			return err == nil, err
		},
		Title: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) string {
			r, err := published(ctx, q, projectID, key)
			if err != nil {
				return ""
			}
			return r.Title
		},
		Guard: func(context.Context, Subject, Actor, bool) error { return ErrReleaseText },
	}
}
