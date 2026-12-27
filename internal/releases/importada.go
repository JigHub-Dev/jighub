package releases

// Una versión que ya se publicó en otra instalación (`jh org importar`): se monta como borrador, con sus adjuntos, y se publica
// aquí sin contarlo como versión nueva. No sale OnPublish (webhooks y avisos) ni se mueve la marca de «la última» que haya.

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Origin es lo que la versión traía de su origen.
type Origin struct {
	CreatedAt   time.Time // cero: la de aquí
	PublishedAt time.Time // cero: CreatedAt o, sin ninguna, ahora
	Latest      bool      // era la marcada como «la última»: se marca solo si aquí nadie marcó otra
	Withdrawn   string    // motivo de la retirada; vacío: no estaba retirada
}

// PublishImported publica el borrador tag como algo que ya estaba publicado. Pide lo mismo que publicarlo (nombre protegido,
// @N retirado); quién puede callar los avisos lo decide quien llama.
func (s *Service) PublishImported(ctx context.Context, p store.Project, cp conv.Project, who trunks.Actor, tag string, o Origin) (Release, error) {
	o.Withdrawn = strings.Join(strings.Fields(o.Withdrawn), " ")
	if utf8.RuneCountInString(o.Withdrawn) > MaxWithdrawReason {
		return Release{}, bad(campoerr.Dato{Field: "withdrawn_reason", Max: MaxWithdrawReason}, "El motivo tiene como mucho %d caracteres.", MaxWithdrawReason) // idioma: no (solo lo llama la API)
	}
	now := time.Now()
	if o.CreatedAt.After(now) || o.PublishedAt.After(now) {
		return Release{}, bad(campoerr.Dato{Field: "published_at", Expected: "una fecha pasada"}, "Las fechas de una versión que ya existía son pasadas.") // idioma: no (solo lo llama la API)
	}
	ctx = trunks.Quiet(ctx) // el marcador tampoco es nuevo
	defer s.lockTag(p.ID, tag)()
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil {
		return Release{}, err
	}
	if !rel.Draft {
		return Release{}, fail("«%s» ya está publicada.", tag) // idioma: no (solo lo llama la API)
	}
	return s.publish(ctx, p, cp, who, rel, &o)
}

// settleOrigin deja en la recién publicada sus fechas, su retirada y su marca, sin avisar.
func (s *Service) settleOrigin(ctx context.Context, p store.Project, rel Release, o Origin) (Release, error) {
	if !o.CreatedAt.IsZero() || !o.PublishedAt.IsZero() {
		created, published := o.CreatedAt, o.PublishedAt
		if created.IsZero() {
			created = rel.CreatedAt
		}
		if published.IsZero() {
			published = created
		}
		if _, err := s.q.SetReleaseDates(ctx, store.SetReleaseDatesParams{ID: rel.ID, CreatedAt: pgtype.Timestamptz{Time: created, Valid: true},
			PublishedAt: pgtype.Timestamptz{Time: published, Valid: true}}); err != nil {
			return Release{}, err
		}
	}
	s.latest.Lock()
	defer s.latest.Unlock()
	switch {
	case o.Withdrawn != "":
		if _, err := s.q.WithdrawRelease(ctx, store.WithdrawReleaseParams{ID: rel.ID, Reason: o.Withdrawn}); err != nil {
			return Release{}, err
		}
	case o.Latest && !rel.Prerelease:
		rows, err := s.q.ListLatestCandidates(ctx, p.ID)
		if err != nil {
			return Release{}, err
		}
		marked := false
		for _, r := range rows {
			marked = marked || r.LatestMarkedAt.Valid
		}
		if !marked {
			if err := s.q.MarkReleaseLatest(ctx, rel.ID); err != nil {
				return Release{}, err
			}
		}
	}
	return s.Get(ctx, p.ID, rel.Tag)
}

// ImportTags pone como marcadores fijos, sin anunciarlos, las etiquetas de git que no tienen versión (nombre ya admisible → @N).
// Devuelve cuántas puso, cuántas ya estaban en ese @N y por qué no entraron las demás.
func (s *Service) ImportTags(ctx context.Context, p store.Project, who trunks.Actor, tags map[string]uint64) (put, had int, refused map[string]error, err error) {
	if s.trunks == nil {
		return 0, 0, nil, ErrNoTrunks
	}
	marks, err := s.trunks.Markers(ctx, p, trunks.PrincipalState{})
	if err != nil {
		return 0, 0, nil, err
	}
	at := map[string]uint64{}
	for _, m := range marks {
		at[strings.ToLower(m.Name)] = m.Tx
	}
	refused = map[string]error{}
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		tx := tags[name]
		if have, ok := at[strings.ToLower(name)]; ok && have == tx {
			had++
			continue
		}
		err := s.trunks.CreateMarker(trunks.Quiet(ctx), p, who, name, "fixed", tx, "Etiqueta de git importada") // idioma: no (se guarda con el marcador)
		switch {
		case err == nil:
			put++
		case trunks.IsUserError(err):
			refused[name] = err
		default:
			return put, had, refused, err
		}
	}
	return put, had, refused, nil
}
