package web

// Un título (de issue o de propuesta) que vuelve se aparta él solo si todas sus copias están en titleCells. Se comprueba
// mirando la base entera: si aparece en cualquier otra columna (jig, auditoría, un texto que lo nombra) no se sabe qué hacer
// con él y se cierra el proyecto. Al volver a eliminarlo, lo apartado de la bandeja y de los eventos no se devuelve.

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"jighub/internal/purgados"
	"jighub/internal/store"
)

// stashedTitle nombra en la lista un título apartado solo; no es una tabla.
const stashedTitle = "titulos"

const titleMark = "(título apartado)" // idioma: no (se guarda en la base y las consultas la buscan)

// minTitle: un título más corto casaría con texto que no es suyo.
const minTitle = 12

// En where y en el vaciado, $1 es el título y $2 el proyecto.
var titleCells = []stashCell{
	wholeTitle("issues"), wholeTitle("proposals"), wholeTitle("discussions"),
	inText("conv_notices", "excerpt", "uuid"),
	inText("notifications", "title", "bigint"), inText("notifications", "body", "bigint"), inJSON("notifications", "detail", "bigint"),
	inText("events", "title", "bigint"), inText("events", "body", "bigint"),
	inJSON("conv_events", "data", "bigint"),
	{"webhook_deliveries", "payload", "uuid", "jsonb", `replace(payload::text, $1::text, '` + titleMark + `')::jsonb`, titleDelivery + ` AND strpos(payload::text, $1::text) > 0`},
	{"webhook_deliveries", "response_excerpt", "uuid", "text", `replace(response_excerpt, $1::text, '` + titleMark + `')`, titleDelivery + ` AND strpos(response_excerpt, $1::text) > 0`},
}

const titleDelivery = `webhook_id IN (SELECT w.id FROM webhooks w JOIN projects p ON p.org_id = w.org_id WHERE p.id = $2::uuid)`

// wholeTitle es la columna del título vigente: solo el valor entero.
func wholeTitle(table string) stashCell {
	return stashCell{table, "title", "uuid", "text", `'` + titleMark + `'`, `project_id = $2::uuid AND title = $1::text`}
}

func inText(table, col, idType string) stashCell {
	return stashCell{table, col, idType, "text", `replace(` + col + `, $1::text, '` + titleMark + `')`, `project_id = $2::uuid AND strpos(` + col + `, $1::text) > 0`}
}

func inJSON(table, col, idType string) stashCell {
	return stashCell{table, col, idType, "jsonb", `replace(` + col + `::text, $1::text, '` + titleMark + `')::jsonb`, `project_id = $2::uuid AND strpos(` + col + `::text, $1::text) > 0`}
}

// quarantinedTitle es el título que dice e en esta base; vacío si no está.
func quarantinedTitle(ctx context.Context, db rowQuerier, e purgados.Entry) (string, error) {
	table, kind := "issues", "issue"
	if e.Kind == purgados.ProposalTitle {
		table, kind = "proposals", "proposal"
	}
	var current string
	var opened time.Time
	err := db.QueryRow(ctx, `SELECT title, created_at FROM `+table+` WHERE project_id = $1 AND number = $2`, e.Project, e.Number).Scan(&current, &opened)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	rows, err := db.Query(ctx, `SELECT data, created_at FROM conv_events WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND kind = 'renamed' ORDER BY id`,
		e.Project, kind, strconv.FormatInt(e.Number, 10))
	if err != nil {
		return "", err
	}
	events, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ev store.ConvEvent, err error) {
		err = r.Scan(&ev.Data, &ev.CreatedAt)
		return ev, err
	})
	if err != nil {
		return "", err
	}
	return purgados.TitleOf(e, opened, current, events)
}

// titleAside dice si el título de e está apartado o se puede apartar solo.
func titleAside(ctx context.Context, db rowQuerier, e purgados.Entry) (bool, error) {
	var already bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM quarantine_stash WHERE line = $1)`, e.Line()).Scan(&already); err != nil || already {
		return already, err
	}
	title, err := quarantinedTitle(ctx, db, e)
	// Con comillas, barras o saltos, dentro de un JSON se escribe distinto y no se encontraría.
	if err != nil || utf8.RuneCountInString(title) < minTitle || title == titleMark || strings.ContainsAny(title, "\"\\\n\r\t") {
		return false, err
	}
	return noOtherCopy(ctx, db, titleCells, func(col string) string { return `strpos(` + col + `::text, $1::text) > 0` }, title, e.Project)
}

// noOtherCopy mira la base entera: ninguna columna de texto cumple match fuera de las filas que cells aparta. args son los
// parámetros que usen match y los where de cells.
func noOtherCopy(ctx context.Context, db rowQuerier, cells []stashCell, match func(col string) string, args ...any) (bool, error) {
	rows, err := db.Query(ctx, `SELECT c.table_name::text, c.column_name::text FROM information_schema.columns c
		JOIN information_schema.tables t USING (table_schema, table_name)
		WHERE c.table_schema = current_schema() AND t.table_type = 'BASE TABLE' AND c.table_name <> 'quarantine_stash'
			AND c.data_type IN ('text', 'character varying', 'json', 'jsonb', 'ARRAY')`)
	if err != nil {
		return false, err
	}
	type column struct{ Table, Name string }
	columns, err := pgx.CollectRows(rows, pgx.RowToStructByPos[column])
	if err != nil {
		return false, err
	}
	var elsewhere []string
	for _, c := range columns {
		q := `EXISTS (SELECT 1 FROM ` + pgx.Identifier{c.Table}.Sanitize() + ` WHERE (` + match(pgx.Identifier{c.Name}.Sanitize()) + `)`
		var skip []string
		for _, t := range cells {
			if t.table == c.Table && t.col == c.Name {
				skip = append(skip, `(`+t.where+`)`)
			}
		}
		if len(skip) > 0 {
			q += ` AND NOT COALESCE(` + strings.Join(skip, " OR ") + `, false)`
		}
		elsewhere = append(elsewhere, q+`)`)
	}
	var found bool
	err = db.QueryRow(ctx, `SELECT `+strings.Join(elsewhere, " OR "), args...).Scan(&found)
	return err == nil && !found, err
}

// El contenido de una versión de propuesta (proposal_changes) se aparta solo, dejado como lo deja su eliminación: con
// purged_bytes puesto nadie actúa con él (proposals.changesFull), así que no se puede unir vacío. $1 es la versión. purged_bytes
// va primero: se calcula con el contenido todavía puesto.
var enteredCells = []stashCell{
	{"proposal_changes", "purged_bytes", "uuid", "bigint", `COALESCE(octet_length(new_content), 0) + octet_length(diff)`,
		`revision_id = $1::uuid AND purged_bytes IS NULL AND (new_content IS NOT NULL OR diff <> '')`},
	{"proposal_changes", "new_content", "uuid", "bytea", `NULL`, `revision_id = $1::uuid AND new_content IS NOT NULL`},
	{"proposal_changes", "diff", "uuid", "text", `''`, `revision_id = $1::uuid AND diff <> ''`},
}

// contentAlone: la copia de lo que entró, con la propuesta unida; los archivos de una versión, sin unir y sin tronco en jig (lo
// que está en jig no se aparta desde aquí). Y ningún comentario suyo pudo copiar el código (anclado, citado, en un bloque o editado).
func contentAlone(ctx context.Context, db rowQuerier, e purgados.Entry) (bool, error) {
	var alone bool
	err := db.QueryRow(ctx, `SELECT CASE WHEN $3::boolean THEN p.state = 'merged'
				ELSE p.state <> 'merged' AND NOT EXISTS (SELECT 1 FROM proposal_trunks t WHERE t.proposal_id = p.id) END
			AND NOT EXISTS (SELECT 1 FROM conv_comments c
			WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = p.number::text
			AND (c.anchor_path IS NOT NULL OR c.edited_at IS NOT NULL OR c.body ~ '(^|\n)>' OR c.body LIKE '%~~~%'
				OR strpos(c.body, repeat(chr(96), 3)) > 0))
		FROM proposal_revisions v JOIN proposals p ON p.id = v.proposal_id WHERE v.id = $1 AND p.project_id = $2`,
		e.ID, e.Project, e.Kind == purgados.Entered).Scan(&alone)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return alone, err
}
