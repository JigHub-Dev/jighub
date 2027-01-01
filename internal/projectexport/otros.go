package projectexport

// Lo que alguien puso en el proyecto y no es código ni conversación: los marcadores con su motivo, las notas de los incidentes
// y la imagen de portada.

import (
	"archive/zip"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

const (
	markersCap       = 10000
	incidentNotesCap = 10000
	chapterTitlesCap = 10000
)

// Marker es un marcador vivo tal como va en marcadores.jsonl. Los guarda jig, no la base.
type Marker struct {
	Name      string    `json:"nombre"`
	Kind      string    `json:"tipo"`
	Tx        uint64    `json:"cambio"`
	Reason    string    `json:"motivo,omitempty"`
	CreatedBy string    `json:"creado_por,omitempty"`
	CreatedAt time.Time `json:"creado,omitzero"`
}

// MarkerSource da los marcadores vivos de p. Si no puede darlos devuelve un *Skipped con el porqué. La pone la web, como Code.
type MarkerSource func(ctx context.Context, p store.Project) ([]Marker, error)

func (w *writing) markers(ctx context.Context) error {
	if w.s.Markers == nil {
		return nil
	}
	list, err := w.s.Markers(ctx, w.p)
	var skipped *Skipped
	if errors.As(err, &skipped) {
		w.note("Los marcadores no van: %s", skipped.Why) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return nil
	}
	if err != nil || len(list) == 0 {
		return err
	}
	slices.SortFunc(list, func(a, b Marker) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	if len(list) > markersCap {
		list = list[:markersCap]
		w.note("Solo van %d marcadores.", markersCap) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}
	enc, err := w.b.lines("marcadores.jsonl")
	if err != nil {
		return err
	}
	for _, m := range list {
		if err := enc.Encode(m); err != nil {
			return err
		}
	}
	return nil
}

// El nombre de una cuenta borrada o apartada no sale.
const incidentNotesQuery = `SELECT jsonb_build_object('tronco', COALESCE(NULLIF(n.trunk, ''), 'principal'), 'incidente', n.incident_id, 'texto', n.body, 'creada', n.created_at,
	'autor', CASE WHEN u.id IS NULL OR u.deleted_at IS NOT NULL OR u.quarantined_at IS NOT NULL THEN '(cuenta no disponible)'
		ELSE u.handle END)
	FROM incident_notes n LEFT JOIN users u ON u.id = n.author_id
	WHERE n.project_id = $1 ORDER BY n.trunk, n.incident_id, n.created_at, n.id LIMIT $2`

// Los títulos de capítulo escritos (historia con zoom). El nombre de una cuenta borrada o apartada no sale.
const chapterTitlesQuery = `SELECT jsonb_build_object('desde', t.first_tx, 'hasta', t.last_tx, 'es', t.title_es, 'en', t.title_en,
	'de_persona', t.by_person, 'actualizado', t.updated_at,
	'autor', CASE WHEN u.id IS NULL OR u.deleted_at IS NOT NULL OR u.quarantined_at IS NOT NULL THEN '(cuenta no disponible)'
		ELSE u.handle END)
	FROM chapter_titles t LEFT JOIN users u ON u.id = t.written_by
	WHERE t.project_id = $1 AND t.title_es <> '' ORDER BY t.first_tx LIMIT $2`

var coverNames = map[string]string{"image/png": "portada.png", "image/jpeg": "portada.jpg", "image/webp": "portada.webp", "image/gif": "portada.gif"}

func (w *writing) rest(ctx context.Context) error {
	if err := w.markers(ctx); err != nil {
		return err
	}
	tx, err := w.s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	_, cut, err := w.changeRows(ctx, tx, "incidentes/notas.jsonl", incidentNotesQuery, incidentNotesCap)
	if err != nil {
		return err
	}
	if cut {
		w.note("Solo van %d notas de incidentes.", incidentNotesCap) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}

	if _, cut, err = w.changeRows(ctx, tx, "historia-titulos.jsonl", chapterTitlesQuery, chapterTitlesCap); err != nil {
		return err
	}
	if cut {
		w.note("Solo van %d títulos de capítulo.", chapterTitlesCap) // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
	}

	var mime string
	var data []byte
	err = tx.QueryRow(ctx, `SELECT mime, data FROM project_covers WHERE project_id = $1`, w.p.ID).Scan(&mime, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	name := coverNames[mime]
	if name == "" {
		w.note("La imagen de portada no va: no es PNG, JPEG, WebP ni GIF.") // idioma: no (se guarda; al pintarlo, textos.EntregaEGuardado)
		return nil
	}
	out, _, ok, err := w.b.create(name, zip.Store, false)
	if err != nil || !ok {
		return err
	}
	_, err = out.Write(data)
	return err
}
