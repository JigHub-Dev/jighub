package web

// Un comentario (o una versión suya) eliminado que vuelve se aparta él solo, sin cerrar su proyecto: cada sitio donde queda
// copia de su texto se vacía y lo que había se guarda en quarantine_stash, de donde vuelve si la línea deja de estar pendiente.
// Así ninguna lectura (páginas, API, avisos, correos, webhooks, búsqueda, feeds, exportaciones) tiene que filtrar nada. Con él
// se apartan sus traslados y los textos que lo citan. Lo que no se sabe dónde acabó (una página de la wiki, un cambio sugerido
// que pudo aplicarse al código, una cita dentro de una revisión) sigue cerrando el proyecto. Las copias de los fragmentos en
// avisos y eventos se apartan igual, y lo que enseña el perfil de una cuenta apartada.
//
// Cada pasada devuelve primero todo lo guardado y vuelve a apartar lo pendiente, en la misma transacción: repetirlo no hace
// nada y no hay un momento en que se lea.

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/purgados"
)

// stashCell es una columna donde puede quedar copia de una pieza. En where, $1 es la pieza y $2 su proyecto.
type stashCell struct{ table, col, idType, colType, blank, where string }

var commentCells = []stashCell{
	{"conv_comments", "body", "uuid", "text", `''`, `id = $1::uuid AND project_id = $2::uuid AND body <> ''`},
	{"conv_comments", "anchor_ctx", "uuid", "jsonb", `NULL`, `id = $1::uuid AND project_id = $2::uuid AND anchor_ctx IS NOT NULL`},
	{"conv_revisions", "body", "bigint", "text", `''`, `comment_id = $1::uuid AND body <> ''`},
	{"conv_notices", "excerpt", "uuid", "text", `''`, `comment_id = $1::uuid AND excerpt <> ''`},
	{"notifications", "body", "bigint", "text", `''`, `project_id = $2::uuid AND body <> '' AND right(href, 39) = '#c-' || $1::text`},
	{"events", "body", "bigint", "text", `''`, `project_id = $2::uuid AND body <> '' AND right(dedupe_key, 48) = ':comentario:' || $1::text`},
	// Sin mirar la organización del webhook: el proyecto pudo cambiar de dueña desde la entrega.
	{"webhook_deliveries", "payload", "uuid", "jsonb", `payload #- '{data,body}'`, `event_type = 'comment.created' AND payload->'data'->>'comment_id' = $1::text AND payload->'data' ? 'body'`},
	{"webhook_deliveries", "response_excerpt", "uuid", "text", `''`, `event_type = 'comment.created' AND payload->'data'->>'comment_id' = $1::text AND response_excerpt <> ''`},
}

// Los avisos de un fragmento llevan su título y un extracto del comentario.
var snippetCells = []stashCell{
	{"events", "body", "bigint", "text", `''`, `subject = 'fragmento ' || $1::text AND body <> ''`},
	{"events", "title", "bigint", "text", `'(fragmento apartado)'`, `subject = 'fragmento ' || $1::text AND title <> '(fragmento apartado)'`},
	{"notifications", "body", "bigint", "text", `''`, `subject = 'fragmento ' || $1::text AND body <> ''`},
	{"notifications", "title", "bigint", "text", `'(fragmento apartado)'`, `subject = 'fragmento ' || $1::text AND title <> '(fragmento apartado)'`},
}

// Lo que el perfil de una cuenta apartada enseña. Con profile_hidden y sin agent_public no sale en listas, búsqueda ni mapa del
// sitio; la ficha da 404 (community.CanSeeProfile).
var accountCells = []stashCell{
	{"users", "profile_hidden", "uuid", "boolean", `true`, `id = $1::uuid AND NOT profile_hidden`},
	{"users", "agent_public", "uuid", "boolean", `false`, `id = $1::uuid AND agent_public`},
	{"users", "display_name", "uuid", "text", `handle`, `id = $1::uuid AND display_name <> handle`},
	{"users", "bio", "uuid", "text", `''`, `id = $1::uuid AND bio <> ''`},
	{"users", "company", "uuid", "text", `''`, `id = $1::uuid AND company <> ''`},
	{"users", "location", "uuid", "text", `''`, `id = $1::uuid AND location <> ''`},
	{"users", "avatar_url", "uuid", "text", `''`, `id = $1::uuid AND avatar_url <> ''`},
	{"users", "profile_readme", "uuid", "text", `''`, `id = $1::uuid AND profile_readme <> ''`},
	{"users", "declared_model", "uuid", "text", `''`, `id = $1::uuid AND declared_model <> ''`},
	{"profile_status", "message", "uuid", "text", `''`, `user_id = $1::uuid AND message <> ''`},
}

// key es la columna que identifica la fila.
func (c stashCell) Key() string {
	if c.table == "profile_status" {
		return "user_id"
	}
	return "id"
}

// stashPiece vacía las copias de una pieza y guarda lo que había. project y comment son nil en un fragmento.
func stashPiece(ctx context.Context, tx pgx.Tx, cells []stashCell, line, piece string, project, comment any) error {
	for _, c := range cells {
		if _, err := tx.Exec(ctx, `WITH v AS (SELECT `+c.Key()+` AS k, `+c.col+`::text AS original FROM `+c.table+` WHERE `+c.where+` FOR UPDATE),
			ch AS (UPDATE `+c.table+` t SET `+c.col+` = `+c.blank+` FROM v WHERE t.`+c.Key()+` = v.k RETURNING v.k::text AS row_id, v.original, t.`+c.col+`::text AS blank)
			INSERT INTO quarantine_stash (project_id, comment_id, line, tbl, col, row_id, original, blank)
			SELECT $2::uuid, $4::uuid, $3::text, '`+c.table+`', '`+c.col+`', row_id, original, blank FROM ch`,
			piece, project, line, comment); err != nil {
			return err
		}
	}
	return nil
}

// restoreStash devuelve a su sitio lo guardado que cumpla filter. Lo de un comentario que ya se eliminó, o de una fila que ya
// no está, se descarta; si en su sitio hay hoy otra cosa, se deja y sigue guardado.
func restoreStash(ctx context.Context, tx pgx.Tx, filter string, args ...any) error {
	type saved struct {
		ID              int64
		Tbl, Col, RowID string
		Original, Blank *string
		CommentID       *uuid.UUID
	}
	rows, err := tx.Query(ctx, `SELECT id, tbl, col, row_id, original, blank, comment_id FROM quarantine_stash `+filter+` ORDER BY id DESC FOR UPDATE`, args...)
	if err != nil {
		return err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[saved])
	if err != nil {
		return err
	}
	cells := slices.Concat(commentCells, snippetCells, accountCells, reviewCells, []stashCell{reviewEventCell}, titleCells, enteredCells)
	for _, v := range all {
		i := slices.IndexFunc(cells, func(c stashCell) bool { return c.table == v.Tbl && c.col == v.Col })
		if i < 0 {
			return errors.New("cuarentena: no se sabe devolver " + v.Tbl + "." + v.Col)
		}
		c := cells[i]
		alive := true
		if v.CommentID != nil {
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM conv_comments WHERE id = $1 AND purged_at IS NULL)`, *v.CommentID).Scan(&alive); err != nil {
				return err
			}
		}
		if alive {
			live := stillThere(c)
			tag, err := tx.Exec(ctx, `UPDATE `+c.table+` SET `+c.col+` = $1::text::`+c.colType+` WHERE `+c.Key()+` = $2::text::`+c.idType+
				` AND `+c.col+`::text IS NOT DISTINCT FROM $3::text`+live, v.Original, v.RowID, v.Blank)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				var there bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+c.table+` WHERE `+c.Key()+` = $1::text::`+c.idType+live+`)`, v.RowID).Scan(&there); err != nil {
					return err
				}
				if there {
					continue
				}
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM quarantine_stash WHERE id = $1`, v.ID); err != nil {
			return err
		}
	}
	return nil
}

// expireExports caduca las exportaciones ya hechas de un proyecto, o que nombran cosas suyas: son copias.
func expireExports(ctx context.Context, tx pgx.Tx, project uuid.UUID) error {
	for _, table := range []string{"project_exports", "issue_exports"} {
		if _, err := tx.Exec(ctx, `UPDATE `+table+` SET state = 'expired' WHERE (project_id = $1 OR $1 = ANY (refs)) AND state IN ('running', 'ready')`, project); err != nil {
			return err
		}
	}
	return nil
}

// piece es un comentario que se aparta, con su proyecto.
type piece struct {
	ID, Project uuid.UUID
}

type pieceText struct {
	piece
	Wiki bool
	// Applies: está en una propuesta o en un cambio, donde un cambio sugerido se puede aplicar al código.
	Applies bool
	Texts   []string
}

// applied dice si su cambio sugerido pudo aplicarse al código.
func (p pieceText) applied() bool {
	return p.Applies && slices.ContainsFunc(p.Texts, conv.SuggestionFence.MatchString)
}

// chainTexts es un comentario con sus traslados y todo lo que dicen o han dicho.
func chainTexts(ctx context.Context, db rowQuerier, id uuid.UUID) ([]pieceText, error) {
	rows, err := db.Query(ctx, `WITH RECURSIVE cadena (id, moved_to) AS (
			SELECT s.id, s.moved_to FROM conv_comments s WHERE s.id = $1
			UNION
			SELECT n.id, n.moved_to FROM cadena k, LATERAL (
				SELECT a.id, a.moved_to FROM conv_comments a WHERE a.moved_to = k.id
				UNION ALL
				SELECT b.id, b.moved_to FROM conv_comments b WHERE b.id = k.moved_to) n)
		SELECT c.id, c.project_id, c.subject_kind = $2, c.subject_kind IN ('proposal', 'land'),
			ARRAY(SELECT c.body UNION ALL SELECT r.body FROM conv_revisions r WHERE r.comment_id = c.id)
		FROM conv_comments c WHERE c.id IN (SELECT k.id FROM cadena k)`, id, conv.WikiKind)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (p pieceText, err error) {
		err = r.Scan(&p.ID, &p.Project, &p.Wiki, &p.Applies, &p.Texts)
		return p, err
	})
}

// minQuoted es desde cuánto una línea citada se reconoce como copia: por debajo («> vale») casaría con cualquier cosa.
const minQuoted = 20

// quotesSQL reconoce en x.t una cita: repite una línea del original como cita ($1), o cita algo y lo enlaza ($2).
const quotesSQL = `(EXISTS (SELECT 1 FROM unnest($1::text[]) n WHERE strpos(x.t, n) > 0)
	OR x.t ~ '(^|\n)>' AND EXISTS (SELECT 1 FROM unnest($2::text[]) l WHERE strpos(x.t, l) > 0))`

// quoteNeedles es con qué se reconoce una cita de own, y sus proyectos.
func quoteNeedles(own []pieceText) (needles, links []string, projects []uuid.UUID) {
	needles = []string{} // nunca nil
	for _, p := range own {
		projects = append(projects, p.Project)
		links = append(links, "#c-"+p.ID.String())
		for _, text := range p.Texts {
			for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
				if l = strings.TrimSpace(l); utf8.RuneCountInString(l) >= minQuoted {
					needles = append(needles, "> "+l)
				}
			}
		}
	}
	return needles, links, projects
}

// quotingComments son los comentarios de projects que citan, hoy o en lo que la cuarentena les tiene guardado.
func quotingComments(ctx context.Context, db rowQuerier, needles, links []string, projects []uuid.UUID) ([]uuid.UUID, error) {
	rows, err := db.Query(ctx, `SELECT c.id FROM conv_comments c WHERE c.project_id = ANY ($3) AND EXISTS (
			SELECT 1 FROM (SELECT c.body AS t UNION ALL SELECT r.body FROM conv_revisions r WHERE r.comment_id = c.id
				UNION ALL SELECT q.original FROM quarantine_stash q WHERE q.comment_id = c.id AND q.col = 'body' AND q.original IS NOT NULL) x
			WHERE `+quotesSQL+`)`, needles, links, projects)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// commentPieces es lo que se aparta por el comentario id: él, sus traslados y lo que lo cita (comentarios y revisiones).
// isolable es false si alguna copia no se puede saber o apartar con seguridad: entonces se cierra el proyecto.
func commentPieces(ctx context.Context, db rowQuerier, id uuid.UUID) (set textSet, isolable bool, err error) {
	own, err := chainTexts(ctx, db, id)
	if err != nil || len(own) == 0 {
		return set, false, err
	}
	var texts []string
	wiki := false
	for _, p := range own {
		if p.applied() {
			return set, false, nil
		}
		wiki = wiki || p.Wiki
		texts = append(texts, p.Texts...)
		set.pieces = append(set.pieces, p.piece)
	}
	ok, err := quotersOf(ctx, db, own, uuid.Nil, &set, &wiki)
	// De la wiki hay copias que no siguen a sus comentarios: se comprueba la base entera.
	if err != nil || !ok || !wiki {
		return set, ok && err == nil, err
	}
	alone, err := verified(ctx, db, texts, set)
	return set, alone, err
}

// closeWhilePurging cierra, mientras se vuelven a eliminar, los proyectos de lo elegido que está apartado: para eliminarlo hay
// que devolver su texto. La pasada de cuarentena que sigue los vuelve a abrir.
func (s *Server) closeWhilePurging(ctx context.Context, chosen []purgados.Entry) error {
	var projects []uuid.UUID
	var lines []string
	for _, e := range chosen {
		if e.Kind == purgados.Comment || e.Kind == purgados.Version || e.Kind == purgados.Review || e.Kind == purgados.IssueTitle || e.Kind == purgados.ProposalTitle || e.Kind == purgados.Entered || e.Kind == purgados.Content || e.Kind == purgados.Summary {
			projects, lines = append(projects, e.Project), append(lines, e.Line())
		}
	}
	if len(lines) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE projects SET quarantined_at = now() WHERE quarantined_at IS NULL
		AND (id = ANY ($1) OR id IN (SELECT project_id FROM quarantine_stash))`, projects)
	return err
}
