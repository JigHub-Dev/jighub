package web

// Lo eliminado no vuelve dentro de una cita. Antes de volver a eliminar un comentario, los textos que lo citaban (apartados
// o no) vuelven con la cita cambiada por «cita eliminada», y sus extractos (avisos, bandeja, eventos, webhooks) se quedan
// vacíos. Si la cita no se puede separar con seguridad, el texto sigue apartado (línea «cita» de quarantine_stash, que no se
// devuelve nunca) y se avisa a su autor para que lo escriba de nuevo.

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/purgados"
	"jighub/internal/store"
)

// heldQuote es la línea de lo que sigue apartado porque su cita no se pudo separar.
const heldQuote = "cita"

const removedQuote = "> cita eliminada"

var reviewCells = []stashCell{
	{"land_reviews", "body", "uuid", "text", `''`, `id = $1::uuid AND project_id = $2::uuid AND body <> ''`},
	{"land_reviews", "resolution", "uuid", "text", `''`, `id = $1::uuid AND project_id = $2::uuid AND resolution <> ''`},
}

var reviewEventCell = stashCell{"conv_events", "data", "bigint", "jsonb", `data - 'body'`, `project_id = $2::uuid AND data->>'review' = $1::text AND data ? 'body'`}

// reviewStash son los sitios con copia del texto field de una revisión: los mismos que vacía su eliminación.
func reviewStash(field string) []stashCell {
	if field != "body" {
		return reviewCells[1:2]
	}
	return []stashCell{reviewCells[0], reviewEventCell, {"conv_notices", "excerpt", "uuid", "text", `''`, `project_id = $2::uuid AND subject_kind = 'land'
		AND subject_key = (SELECT r.tx::text FROM land_reviews r WHERE r.id = $1::uuid) AND kind IN ('review', 'review_ok') AND excerpt <> ''`}}
}

func reviewText(ctx context.Context, db rowQuerier, e purgados.Entry) (text string, err error) {
	err = db.QueryRow(ctx, `SELECT CASE $3::text WHEN 'body' THEN body ELSE resolution END FROM land_reviews WHERE id = $1 AND project_id = $2`,
		e.ID, e.Project, e.Field).Scan(&text)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return text, err
}

type reviewRef struct {
	ID, Project uuid.UUID
	Field       string
}

// textSet es todo lo que se aparta por un texto eliminado: comentarios, textos de revisión y, de un resumen por lotes, su entrada.
type textSet struct {
	line     string
	pieces   []piece
	reviews  []reviewRef
	summary  int64     // la entrada del resumen; 0 si no es uno
	ProjectV uuid.UUID `json:"-"`
}

// Las copias de un resumen por lotes; $1 es su entrada en la línea de tiempo.
var summaryStash = []stashCell{
	{"conv_events", "data", "bigint", "jsonb", `data - 'body'`, `id = $1::bigint AND project_id = $2::uuid AND data ? 'body'`},
	{"conv_notices", "excerpt", "uuid", "text", `''`, `project_id = $2::uuid AND subject_kind = 'land' AND comment_id IS NULL
		AND subject_key = (SELECT v.subject_key FROM conv_events v WHERE v.id = $1::bigint) AND excerpt <> ''`},
}

// stillThere es la condición para devolver algo guardado: lo que entretanto se eliminó de la forma normal se queda vacío.
func stillThere(c stashCell) string {
	switch c.table {
	case "conv_revisions":
		return ` AND purged_at IS NULL`
	case "land_reviews":
		return ` AND ` + c.col + `_purged_at IS NULL`
	case "conv_events":
		return ` AND NOT (data ? 'body_purged') AND NOT EXISTS (SELECT 1 FROM land_reviews r WHERE r.id::text = conv_events.data->>'review' AND r.body_purged_at IS NOT NULL)`
	case "conv_notices": // los extractos no dicen de qué revisión son
		return ` AND (comment_id IS NOT NULL OR subject_kind <> 'land'
			OR NOT EXISTS (SELECT 1 FROM land_reviews r WHERE r.project_id = conv_notices.project_id AND r.tx::text = conv_notices.subject_key AND r.body_purged_at IS NOT NULL)
			AND NOT EXISTS (SELECT 1 FROM conv_events v WHERE v.project_id = conv_notices.project_id AND v.subject_kind = 'land' AND v.subject_key = conv_notices.subject_key AND v.data ? 'body_purged'))`
	}
	return ""
}

// quotersOf añade a set lo que cita a own. ok es false si alguno llevó un cambio sugerido que pudo aplicarse.
func quotersOf(ctx context.Context, db rowQuerier, own []pieceText, except uuid.UUID, set *textSet, wiki *bool) (ok bool, err error) {
	needles, links, projects := quoteNeedles(own)
	rows, err := db.Query(ctx, `SELECT r.id, r.project_id, x.field FROM land_reviews r
		CROSS JOIN LATERAL (VALUES ('body', r.body), ('resolution', r.resolution)) x(field, t)
		WHERE r.project_id = ANY ($3) AND r.id <> $4 AND `+quotesSQL, needles, links, projects, except)
	if err != nil {
		return false, err
	}
	reviews, err := pgx.CollectRows(rows, pgx.RowToStructByPos[reviewRef])
	if err != nil {
		return false, err
	}
	set.reviews = append(set.reviews, reviews...)
	quoting, err := quotingComments(ctx, db, needles, links, projects)
	if err != nil {
		return false, err
	}
	for _, q := range quoting {
		chain, err := chainTexts(ctx, db, q)
		if err != nil {
			return false, err
		}
		for _, p := range chain {
			if p.applied() {
				return false, nil
			}
			*wiki = *wiki || p.Wiki
			if !slices.Contains(set.pieces, p.piece) {
				set.pieces = append(set.pieces, p.piece)
			}
		}
	}
	return true, nil
}

// reviewPieces es commentPieces para el texto de una revisión.
func reviewPieces(ctx context.Context, db rowQuerier, e purgados.Entry) (set textSet, isolable bool, err error) {
	text, err := reviewText(ctx, db, e)
	if err != nil || conv.SuggestionFence.MatchString(text) {
		return set, false, err
	}
	set.reviews = []reviewRef{{e.ID, e.Project, e.Field}}
	wiki := false
	ok, err := quotersOf(ctx, db, []pieceText{{piece: piece{e.ID, e.Project}, Texts: []string{text}}}, e.ID, &set, &wiki)
	if err != nil || !ok || !wiki {
		return set, ok && err == nil, err
	}
	alone, err := verified(ctx, db, []string{text}, set)
	return set, alone, err
}

func summaryText(ctx context.Context, db rowQuerier, e purgados.Entry) (id int64, text string, err error) {
	err = db.QueryRow(ctx, `SELECT id, coalesce(data->>'body', '') FROM conv_events WHERE project_id = $1 AND subject_kind = 'land' AND subject_key = $2
		AND kind = 'review_submitted' AND created_at = $3 LIMIT 1`, e.Project, strconv.FormatInt(e.Number, 10), e.From).Scan(&id, &text)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", nil
	}
	return id, text, err
}

// summaryPieces es lo mismo para un resumen por lotes. Sus avisos no tienen una lista de sitios como los de una revisión: se
// comprueba siempre la base entera.
func summaryPieces(ctx context.Context, db rowQuerier, e purgados.Entry) (set textSet, isolable bool, err error) {
	var already bool
	if err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM quarantine_stash WHERE line = $1)`, e.Line()).Scan(&already); err != nil || already {
		return set, already, err
	}
	id, text, err := summaryText(ctx, db, e)
	if err != nil || text == "" || conv.SuggestionFence.MatchString(text) {
		return set, false, err
	}
	set.summary, set.ProjectV = id, e.Project
	wiki := false
	ok, err := quotersOf(ctx, db, []pieceText{{piece: piece{uuid.Nil, e.Project}, Texts: []string{text}}}, uuid.Nil, &set, &wiki)
	if err != nil || !ok {
		return set, false, err
	}
	alone, err := verified(ctx, db, []string{text}, set)
	return set, alone, err
}

// verified dice si texts no aparecen en ninguna columna fuera de lo que set aparta. Se busca el principio de cada línea larga;
// sin ninguna no se puede comprobar.
func verified(ctx context.Context, db rowQuerier, texts []string, set textSet) (bool, error) {
	var needles []string
	for _, text := range texts {
		for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
			// Con comillas, barras o tabuladores, dentro de un JSON se escribe distinto.
			if r := []rune(strings.TrimSpace(l)); len(r) >= minQuoted && !strings.ContainsAny(string(r[:minQuoted]), "\"\\\t") {
				needles = append(needles, string(r[:minQuoted]))
			}
		}
	}
	if len(needles) == 0 {
		return false, nil
	}
	var covered []stashCell
	cover := func(cells []stashCell, piece string, project uuid.UUID) {
		// Son identificadores: escritos en la consulta, sin parámetros por pieza.
		literal := strings.NewReplacer("$1", "'"+piece+"'", "$2", "'"+project.String()+"'")
		for _, c := range cells {
			c.where = literal.Replace(c.where)
			covered = append(covered, c)
		}
	}
	for _, p := range set.pieces {
		cover(commentCells, p.ID.String(), p.Project)
	}
	for _, r := range set.reviews {
		cover(reviewStash(r.Field), r.ID.String(), r.Project)
	}
	if set.summary != 0 {
		cover(summaryStash, strconv.FormatInt(set.summary, 10), set.ProjectV)
	}
	return noOtherCopy(ctx, db, covered, func(col string) string {
		return `EXISTS (SELECT 1 FROM unnest($1::text[]) n WHERE strpos(` + col + `::text, n) > 0)`
	}, needles)
}

// stashSet aparta set.
func stashSet(ctx context.Context, tx pgx.Tx, set textSet) error {
	aside := func(cells []stashCell, piece string, project uuid.UUID, comment any) error {
		if err := stashPiece(ctx, tx, cells, set.line, piece, project, comment); err != nil {
			return err
		}
		return expireExports(ctx, tx, project)
	}
	for _, p := range set.pieces {
		if err := aside(commentCells, p.ID.String(), p.Project, p.ID); err != nil {
			return err
		}
	}
	for _, r := range set.reviews {
		if err := aside(reviewStash(r.Field), r.ID.String(), r.Project, nil); err != nil {
			return err
		}
	}
	if set.summary != 0 {
		return aside(summaryStash, strconv.FormatInt(set.summary, 10), set.ProjectV, nil)
	}
	return nil
}

// withoutQuote es text con las citas del original cambiadas por removedQuote; ok es false si no se puede saber qué quitar o
// algo de lo citado quedaría.
func withoutQuote(text string, needles, links []string) (out string, ok bool) {
	raw := func(s string) bool {
		return slices.ContainsFunc(needles, func(n string) bool { return strings.Contains(s, strings.TrimPrefix(n, "> ")) })
	}
	linked := slices.ContainsFunc(links, func(l string) bool { return strings.Contains(text, l) })
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	quoted := func(i int) bool { return strings.HasPrefix(strings.TrimLeft(lines[i], " "), ">") }
	var blocks, hit [][2]int
	for i := 0; i < len(lines); i++ {
		if !quoted(i) {
			continue
		}
		b := [2]int{i, i + 1}
		for b[1] < len(lines) && quoted(b[1]) {
			b[1]++
		}
		blocks = append(blocks, b)
		if raw(strings.Join(lines[b[0]:b[1]], "\n")) {
			hit = append(hit, b)
		}
		i = b[1] - 1
	}
	if len(hit) == 0 {
		switch {
		case raw(text):
			return "", false
		case !linked || len(blocks) == 0:
			return text, true
		case len(blocks) > 1:
			return "", false
		}
		hit = blocks
	}
	var kept []string
	from := 0
	for _, b := range hit {
		// Una línea pegada a la cita y sin «>» sigue siendo cita en Markdown.
		if b[1] < len(lines) && strings.TrimSpace(lines[b[1]]) != "" {
			return "", false
		}
		kept = append(append(kept, lines[from:b[0]]...), removedQuote)
		from = b[1]
	}
	out = strings.Join(append(kept, lines[from:]...), "\n")
	return out, !raw(out)
}

// releaseForPurge devuelve lo apartado de los comentarios que se van a volver a eliminar (y lo de sus líneas) y, en la misma
// transacción, quita sus citas de los textos ajenos.
func (s *Server) releaseForPurge(ctx context.Context, lines []string, comments []uuid.UUID, reviews []purgados.Entry) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		ids := slices.Clone(comments)
		for _, id := range comments {
			chain, err := chainTexts(ctx, tx, id)
			if err != nil {
				return err
			}
			for _, p := range chain {
				ids = append(ids, p.ID)
			}
		}
		const filter = `WHERE line <> $1 AND (comment_id IS NOT NULL AND (line = ANY ($2) OR comment_id = ANY ($3))
			OR comment_id IS NULL AND tbl IN ('land_reviews', 'conv_events', 'conv_notices', 'issues', 'proposals', 'discussions', 'webhook_deliveries', 'proposal_changes') AND line = ANY ($2))`
		if err := restoreStash(ctx, tx, filter, heldQuote, lines, ids); err != nil {
			return err
		}
		var owns [][]pieceText
		for _, id := range comments {
			own, err := chainTexts(ctx, tx, id)
			if err != nil {
				return err
			}
			owns = append(owns, own)
		}
		for _, e := range reviews {
			text, err := reviewText(ctx, tx, e)
			if e.Kind == purgados.Summary {
				_, text, err = summaryText(ctx, tx, e)
			}
			if err != nil {
				return err
			}
			owns = append(owns, []pieceText{{piece: piece{e.ID, e.Project}, Texts: []string{text}}})
		}
		for _, own := range owns {
			if len(own) == 0 {
				continue
			}
			needles, links, projects := quoteNeedles(own)
			quoting, err := quotingComments(ctx, tx, needles, links, projects)
			if err != nil {
				return err
			}
			quoting = slices.DeleteFunc(quoting, func(q uuid.UUID) bool { return slices.Contains(ids, q) })
			if err := restoreStash(ctx, tx, filter, heldQuote, []string{}, quoting); err != nil {
				return err
			}
			for _, q := range quoting {
				if err := s.cleanQuoter(ctx, tx, q, needles, links); err != nil {
					return err
				}
			}
			if err := s.cleanReviews(ctx, tx, needles, links, projects); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Server) cleanQuoter(ctx context.Context, tx pgx.Tx, id uuid.UUID, needles, links []string) error {
	var project uuid.UUID
	var author *uuid.UUID
	var body, kind, key, org, slug string
	if err := tx.QueryRow(ctx, `SELECT c.project_id, c.author_id, c.body, c.subject_kind, c.subject_key, o.slug, p.slug FROM conv_comments c
		JOIN projects p ON p.id = c.project_id JOIN organizations o ON o.id = p.org_id WHERE c.id = $1 FOR UPDATE OF c`, id).
		Scan(&project, &author, &body, &kind, &key, &org, &slug); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id, body FROM conv_revisions WHERE comment_id = $1 FOR UPDATE`, id)
	if err != nil {
		return err
	}
	type revision struct {
		ID   int64
		Body string
	}
	revisions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[revision])
	if err != nil {
		return err
	}
	clean, safe := withoutQuote(body, needles, links)
	for i, r := range revisions {
		var ok bool
		revisions[i].Body, ok = withoutQuote(r.Body, needles, links)
		safe = safe && ok
	}
	cells := commentCells
	if safe {
		if err := store.New(tx).UnquoteCommentBody(ctx, store.UnquoteCommentBodyParams{ID: id, Body: clean}); err != nil {
			return err
		}
		for _, r := range revisions {
			if err := store.New(tx).UnquoteRevisionBody(ctx, store.UnquoteRevisionBodyParams{ID: r.ID, Body: r.Body}); err != nil {
				return err
			}
		}
		// Los extractos no se devuelven nunca.
		cells = slices.DeleteFunc(slices.Clone(cells), func(c stashCell) bool { return c.table == "conv_comments" || c.table == "conv_revisions" })
	}
	line := heldQuote
	if safe {
		line = heldQuote + " copia"
	}
	if err := stashPiece(ctx, tx, cells, line, id.String(), project, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM quarantine_stash WHERE line = $1 AND comment_id = $2`, heldQuote+" copia", id); err != nil {
		return err
	}
	if err := expireExports(ctx, tx, project); err != nil {
		return err
	}
	if safe || author == nil {
		return nil
	}
	path := "/" + org + "/" + slug
	if k, ok := s.conv.KindOf(kind); ok {
		path += k.Path(key)
	}
	return tellQuoter(ctx, tx, *author, project, path+"#c-"+id.String())
}

// cleanReviews hace lo mismo con los textos de revisión, que no se apartan: citando, cierran el proyecto mientras pende.
func (s *Server) cleanReviews(ctx context.Context, tx pgx.Tx, needles, links []string, projects []uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT r.id, r.project_id, r.tx, r.reviewer_id, r.body, r.resolution, o.slug, p.slug FROM land_reviews r
		JOIN projects p ON p.id = r.project_id JOIN organizations o ON o.id = p.org_id
		WHERE r.project_id = ANY ($3) AND EXISTS (SELECT 1 FROM (VALUES (r.body), (r.resolution)) x(t) WHERE `+quotesSQL+`) FOR UPDATE OF r`,
		needles, links, projects)
	if err != nil {
		return err
	}
	type review struct {
		ID, Project      uuid.UUID
		Tx               int64
		Reviewer         *uuid.UUID
		Body, Resolution string
		Org, Slug        string
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[review])
	if err != nil {
		return err
	}
	for _, r := range all {
		for i, text := range []string{r.Body, r.Resolution} {
			clean, ok := withoutQuote(text, needles, links)
			switch {
			case !ok:
				if err := stashPiece(ctx, tx, reviewCells[i:i+1], heldQuote, r.ID.String(), r.Project, nil); err != nil {
					return err
				}
				if r.Reviewer != nil {
					if err := tellQuoter(ctx, tx, *r.Reviewer, r.Project, "/"+r.Org+"/"+r.Slug+"/cambio/"+strconv.FormatInt(r.Tx, 10)); err != nil {
						return err
					}
				}
			case clean != text:
				if _, err := tx.Exec(ctx, `UPDATE land_reviews SET `+reviewCells[i].col+` = $2 WHERE id = $1`, r.ID, clean); err != nil {
					return err
				}
			}
		}
		if err := store.New(tx).UnquoteReviewEvents(ctx, store.UnquoteReviewEventsParams{ProjectID: r.Project, Review: r.ID.String()}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE conv_notices SET excerpt = '' WHERE project_id = $1 AND subject_kind = 'land' AND subject_key = $2
			AND kind IN ('review', 'review_ok') AND excerpt <> ''`, r.Project, strconv.FormatInt(r.Tx, 10)); err != nil {
			return err
		}
		if err := expireExports(ctx, tx, r.Project); err != nil {
			return err
		}
	}
	return nil
}

func tellQuoter(ctx context.Context, tx pgx.Tx, user, project uuid.UUID, href string) error {
	_, err := tx.Exec(ctx, `INSERT INTO notifications (user_id, project_id, kind, urgency, title, body, href)
		SELECT COALESCE(u.responsible_user_id, u.id), $2, 'mencion', 'inmediata', 'Edita un texto tuyo que quedó apartado',
			'Citaba algo eliminado y no se pudo separar la cita. Escríbelo de nuevo sin ella.', $3 FROM users u WHERE u.id = $1`,
		user, project, href)
	return err
}
