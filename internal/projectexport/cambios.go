package projectexport

// Lo que se dijo de los cambios ya dentro de principal («revisar tras entrar»): el registro de cada @N con su porqué y sus
// notas, las revisiones, las peticiones de revisión y los comentarios. El código va aparte y la historia se pide aparte: sin
// ella, este es el sitio del archivo donde queda por qué se hizo cada cosa.

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ChangesDir es la carpeta del zip con lo de los cambios.
const ChangesDir = "cambios"

const (
	changeLogCap    = 100000 // cambios en el registro, los más nuevos
	changeRowsCap   = 50000  // revisiones y, aparte, peticiones de revisión
	changeThreadCap = 10000  // cambios con comentarios
)

type changeCounts struct {
	Logged    int `json:"en_el_registro"`
	Reviews   int `json:"revisiones"`
	Requests  int `json:"peticiones_de_revision"`
	Commented int `json:"con_comentarios"`
}

// El correo de una firma traída de git no sale (tampoco en `autor_git`, el autor de lo subido desde git): ni el de «Nombre
// <correo>», ni un nombre que sea solo el correo, ni el de las
// firmas «<correo>» que un motivo o unas notas traigan escritas (Signed-off-by, Co-Authored-By).
const changeLogQuery = `SELECT jsonb_strip_nulls(jsonb_build_object('cambio', t.tx, 'tipo', t.kind, 'deshace', t.of_tx, 'fecha', t.landed_at,
	'agente', NULLIF(t.agent, ''), 'modelo', t.model,
	'persona', NULLIF(CASE WHEN regexp_replace(COALESCE(t.human, ''), '\s*<[^>]*>', '', 'g') LIKE '%@%' THEN ''
		ELSE regexp_replace(COALESCE(t.human, ''), '\s*<[^>]*>', '', 'g') END, ''),
	'autor_git', NULLIF(CASE WHEN regexp_replace(t.git_author, '\s*<[^>]*>', '', 'g') LIKE '%@%' THEN ''
		ELSE regexp_replace(t.git_author, '\s*<[^>]*>', '', 'g') END, ''),
	'motivo', regexp_replace(t.motive, '\s*<[^<>[:space:]]+@[^<>[:space:]]+>', '', 'g'),
	'tarea', regexp_replace(NULLIF(t.task, ''), '\s*<[^<>[:space:]]+@[^<>[:space:]]+>', '', 'g'), 'archivos', t.files,
	'notas', regexp_replace(n.notes, '\s*<[^<>[:space:]]+@[^<>[:space:]]+>', '', 'g'),
	'etiquetas', (SELECT jsonb_agg(l.name ORDER BY lower(l.name)) FROM label_applications a JOIN labels l ON l.id = a.label_id
		WHERE a.project_id = t.project_id AND a.subject_kind = 'land' AND a.subject_key = t.tx::text)))
	FROM trunk_index t LEFT JOIN trunk_notes n ON n.project_id = t.project_id AND n.tx = t.tx
	WHERE t.project_id = $1 ORDER BY t.tx DESC LIMIT $2`

const changeReviewsQuery = `SELECT jsonb_strip_nulls(jsonb_build_object('cambio', tx, 'veredicto', state, 'texto', body,
	'autor', reviewer_name, 'clase_de_autor', reviewer_kind, 'de_parte_interesada', by_party, 'creada', created_at,
	'resuelta', resolved_at, 'retirada', withdrawn_at, 'resuelta_por', resolved_by, 'resolucion', NULLIF(resolution, ''),
	'texto_eliminado', CASE WHEN body_purged_at IS NOT NULL THEN true END))
	FROM land_reviews WHERE project_id = $1 ORDER BY tx, created_at, id LIMIT $2`

const changeRequestsQuery = `SELECT jsonb_strip_nulls(jsonb_build_object('cambio', tx, 'pedida_a', requested_name,
	'pedida_por', requested_by_name, 'nota', NULLIF(note, ''), 'estado', state, 'creada', created_at, 'cerrada', closed_at,
	'cerrada_por', closed_by))
	FROM review_requests WHERE project_id = $1 ORDER BY tx, created_at, id LIMIT $2`

// Los cambios con algo que leer: sin borradores de revisión ni hilos borrados enteros.
const changeThreadsQuery = `SELECT subject_key FROM conv_comments
	WHERE project_id = $1 AND subject_kind = 'land' AND pending_by IS NULL AND deleted_at IS NULL AND subject_key ~ '^[0-9]{1,18}$'
	GROUP BY subject_key ORDER BY subject_key::bigint LIMIT $2`

// changes lee en una foto (REPEATABLE READ), como las propuestas.
func (w *writing) changes(ctx context.Context) error {
	tx, err := w.s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	var counts changeCounts
	for _, part := range []struct {
		file, query string
		what        idioma.Texto
		max         int
		n           *int
	}{
		{"registro.jsonl", changeLogQuery, textos.EntregaACambiosRegistro, changeLogCap, &counts.Logged},
		{"revisiones.jsonl", changeReviewsQuery, textos.EntregaARevisionesCambios, changeRowsCap, &counts.Reviews},
		{"peticiones.jsonl", changeRequestsQuery, textos.EntregaAPeticionesRevision, changeRowsCap, &counts.Requests},
	} {
		n, cut, err := w.changeRows(ctx, tx, ChangesDir+"/"+part.file, part.query, part.max)
		if err != nil {
			return err
		}
		*part.n = n
		if cut {
			w.noteT(func(ctx context.Context) string { return textos.EntregaASoloN.T(ctx, part.max, part.what.T(ctx)) })
		}
	}

	rows, err := tx.Query(ctx, changeThreadsQuery, w.p.ID, changeThreadCap+1)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	if len(keys) > changeThreadCap {
		keys = keys[:changeThreadCap]
		w.noteT(func(ctx context.Context) string { return textos.EntregaASoloComentarios.T(ctx, changeThreadCap) })
	}
	q := store.New(tx)
	var hidden int32
	// Las imágenes y archivos que enlazan estos textos (los traídos al importar) tienen su propio tope.
	w.talkBytes, w.talkLeft = 0, 0
	for _, key := range keys {
		w.talk = w.talk[:0]
		n, err := w.comments(ctx, q, ChangesDir+"/"+key, "land", key)
		if err != nil {
			return err
		}
		hidden += n
		if err := w.textFiles(ctx, q, ChangesDir+"/-/"); err != nil {
			return err
		}
	}
	if left := w.talkLeft; left > 0 {
		w.noteT(func(ctx context.Context) string {
			return textos.EntregaBCambiosImagenes.T(ctx, w.max.DiscussionFilesBytes>>20, left)
		})
	}
	w.talkBytes, w.talkLeft = 0, 0
	counts.Commented = len(keys)
	if hidden > 0 {
		w.noteT(func(ctx context.Context) string { return textos.EntregaACambiosOcultos.T(ctx, int(hidden)) })
	}
	if counts != (changeCounts{}) {
		w.idx.Changes = &counts
	}
	return nil
}

// changeRows escribe en name, un valor por línea, lo que dé query (una columna jsonb). Sin filas no crea el archivo; cut dice
// si quedaron filas fuera del tope.
func (w *writing) changeRows(ctx context.Context, tx pgx.Tx, name, query string, max int) (n int, cut bool, err error) {
	rows, err := tx.Query(ctx, query, w.p.ID, max+1)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	var enc *json.Encoder
	for rows.Next() {
		if n == max {
			return n, true, nil
		}
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return n, false, err
		}
		if enc == nil {
			if enc, err = w.b.lines(name); err != nil {
				return n, false, err
			}
		}
		if err := enc.Encode(json.RawMessage(raw)); err != nil {
			return n, false, err
		}
		n++
	}
	return n, false, rows.Err()
}
