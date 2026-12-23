package web

// Lo anotado como eliminado que una restauración trajo de vuelta y no se ha borrado (con JIGHUB_PURGA=contar, todo; con
// «borrar», las cuentas) queda en cuarentena: una marca quarantined_at que no destruye nada, se recalcula en cada arranque
// desde la lista y se quita sola cuando deja de estar pendiente. La cuenta no abre sesión ni le sirven sus sesiones, tokens ni
// autorizaciones; la imagen (de un issue o de la wiki) y el fragmento no se sirven; un comentario se aparta él solo con sus
// copias (cuarentena_texto.go); y cualquier otro texto de un proyecto, una ejecución o un reporte de seguridad cierran el
// proyecto entero (authz.Resource Closed), porque no se sabe apartar todas sus copias. Quien administra lo ve en
// «Borrados restaurados» y puede volver a eliminar lo que no sean cuentas.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/purgados"
	"jighub/internal/rls"
	"jighub/internal/store"
)

const quarantinePath = restoredPath + "/cuarentena"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("POST "+quarantinePath, s.adminOnly(s.adminQuarantinePurge))
	})
}

// quarantineTables son las tablas con quarantined_at (menos conv_comments, que se aparta por copias), y cómo se le nombra a quien administra una fila de cada una.
var quarantineTables = []struct{ name, label string }{
	{"users", `SELECT '@' || handle FROM users WHERE id = $1`},
	{stashedTitle, `SELECT o.slug || '/' || p.slug FROM projects p JOIN organizations o ON o.id = p.org_id WHERE p.id = $1`},
	{stashedReview, `SELECT o.slug || '/' || p.slug FROM land_reviews r JOIN projects p ON p.id = r.project_id JOIN organizations o ON o.id = p.org_id WHERE r.id = $1`},
	{stashed, `SELECT o.slug || '/' || p.slug FROM conv_comments c JOIN projects p ON p.id = c.project_id JOIN organizations o ON o.id = p.org_id WHERE c.id = $1`},
	{"projects", `SELECT o.slug || '/' || p.slug FROM projects p JOIN organizations o ON o.id = p.org_id WHERE p.id = $1`},
	{"issue_images", `SELECT o.slug || '/' || p.slug FROM issue_images i JOIN projects p ON p.id = i.project_id JOIN organizations o ON o.id = p.org_id WHERE i.id = $1`},
	{"snippets", `SELECT 'fragmento de @' || u.handle FROM snippets s JOIN users u ON u.id = s.owner_id WHERE s.id = $1`},
	{"wiki_images", `SELECT o.slug || '/' || p.slug FROM wiki_images i JOIN projects p ON p.id = i.project_id JOIN organizations o ON o.id = p.org_id WHERE i.id = $1`},
}

// quarantineQuery dice qué fila hay que apartar por e: la tabla y la consulta que da su identificador si esta base sigue
// teniendo lo eliminado. Se busca solo por identificadores. Tabla vacía: e no aparta nada.
func quarantineQuery(e purgados.Entry) (table, query string, args []any) {
	switch e.Kind {
	case purgados.Account:
		return "users", `SELECT id FROM users WHERE id = $1 AND deleted_at IS NULL`, []any{e.ID}
	case purgados.Image:
		return "issue_images", `SELECT id FROM issue_images WHERE id = $1`, []any{e.ID}
	case purgados.Snippet:
		return "snippets", `SELECT id FROM snippets WHERE id = $1`, []any{e.ID}
	case purgados.SnippetVersion:
		return "snippets", `SELECT snippet_id FROM snippet_versions WHERE snippet_id = $1 AND rev = $2`, []any{e.ID, e.Number}
	case purgados.SnippetComment:
		return "snippets", `SELECT snippet_id FROM snippet_comments WHERE id = $1`, []any{e.ID}
	case purgados.Comment, purgados.Version:
		return "projects", `SELECT project_id FROM conv_comments WHERE id = $1 AND project_id = $2 AND purged_at IS NULL`, []any{e.ID, e.Project}
	case purgados.IssueTitle:
		return "projects", `SELECT project_id FROM issues WHERE project_id = $1 AND number = $2`, []any{e.Project, e.Number}
	case purgados.ProposalTitle:
		return "projects", `SELECT project_id FROM proposals WHERE project_id = $1 AND number = $2`, []any{e.Project, e.Number}
	case purgados.Review:
		return "projects", `SELECT project_id FROM land_reviews WHERE id = $1 AND project_id = $2
			AND CASE $3::text WHEN 'body' THEN body_purged_at IS NULL ELSE resolution_purged_at IS NULL END
			AND (CASE $3::text WHEN 'body' THEN body <> '' ELSE resolution <> '' END
				OR EXISTS (SELECT 1 FROM quarantine_stash q WHERE q.tbl = 'land_reviews' AND q.col = $3::text AND q.row_id = $1::text))`,
			[]any{e.ID, e.Project, e.Field}
	case purgados.Summary:
		return "projects", `SELECT project_id FROM conv_events WHERE project_id = $1 AND subject_kind = 'land' AND subject_key = $2
			AND kind = 'review_submitted' AND created_at = $3
			AND (coalesce(data->>'body', '') <> '' OR EXISTS (SELECT 1 FROM quarantine_stash q WHERE q.tbl = 'conv_events' AND q.row_id = conv_events.id::text)) LIMIT 1`,
			[]any{e.Project, strconv.FormatInt(e.Number, 10), e.From}
	case purgados.Content, purgados.Entered:
		return "projects", `SELECT p.project_id FROM proposal_revisions v JOIN proposals p ON p.id = v.proposal_id
			WHERE v.id = $1 AND p.project_id = $2`, []any{e.ID, e.Project}
	case purgados.Run:
		return "projects", `SELECT project_id FROM task_runs WHERE id = $1 AND project_id = $2`, []any{e.ID, e.Project}
	case purgados.Report:
		return "projects", `SELECT project_id FROM security_reports WHERE id = $1 AND project_id = $2`, []any{e.ID, e.Project}
	case purgados.Question:
		return "projects", `SELECT project_id FROM agent_questions WHERE id = $1 AND project_id = $2`, []any{e.ID, e.Project}
	}
	return "", "", nil
}

// stashed es la tabla de un comentario que se aparta él solo, sin marca.
const stashed = "conv_comments"

// stashedReview es la tabla del texto de una revisión que se aparta él solo.
const stashedReview = "land_reviews"

type rowQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// quarantineRow es la fila que e aparta en esta base; tabla vacía si no hay ninguna.
func quarantineRow(ctx context.Context, db rowQuerier, e purgados.Entry) (table string, id uuid.UUID, err error) {
	table, query, args := quarantineQuery(e)
	if table == "" {
		return "", uuid.Nil, nil
	}
	err = db.QueryRow(ctx, query, args...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) && e.Kind == purgados.Image { // la misma clase para las de la wiki
		table = "wiki_images"
		err = db.QueryRow(ctx, `SELECT id FROM wiki_images WHERE id = $1`, e.ID).Scan(&id)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return "", uuid.Nil, nil
	}
	if err == nil && (e.Kind == purgados.Comment || e.Kind == purgados.Version) {
		_, alone, err := commentPieces(ctx, db, e.ID)
		if err != nil {
			return "", uuid.Nil, err
		}
		if alone {
			return stashed, e.ID, nil
		}
	}
	if err == nil && e.Kind == purgados.Review {
		_, alone, err := reviewPieces(ctx, db, e)
		if err != nil {
			return "", uuid.Nil, err
		}
		if alone {
			return stashedReview, e.ID, nil
		}
	}
	if err == nil && (e.Kind == purgados.IssueTitle || e.Kind == purgados.ProposalTitle) {
		aside, err := titleAside(ctx, db, e)
		if err != nil {
			return "", uuid.Nil, err
		}
		if aside {
			return stashedTitle, id, nil
		}
	}
	if err == nil && e.Kind == purgados.Summary {
		_, alone, err := summaryPieces(ctx, db, e)
		if err != nil {
			return "", uuid.Nil, err
		}
		if alone {
			return stashedTitle, id, nil
		}
	}
	if err == nil && (e.Kind == purgados.Entered || e.Kind == purgados.Content) {
		alone, err := contentAlone(ctx, db, e)
		if err != nil {
			return "", uuid.Nil, err
		}
		if alone {
			return stashedTitle, id, nil // como un título: la lista enseña su proyecto
		}
	}
	return table, id, err
}

// quarantine deja apartado exactamente lo de pending: marca o vacía lo que falta y suelta lo demás.
func (s *Server) quarantine(ctx context.Context, pending []purgados.Entry) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := restoreStash(ctx, tx, `WHERE line <> $1`, heldQuote); err != nil {
			return err
		}
		found := map[string][]uuid.UUID{}
		// Primero se mira todo y después se vacía: lo ya vaciado no dejaría ver qué más hay que apartar.
		var texts []textSet
		type snippet struct { // o una cuenta
			line string
			id   uuid.UUID
		}
		var snippets, people []snippet
		var titles []purgados.Entry
		for _, e := range pending {
			table, id, err := quarantineRow(ctx, tx, e)
			if err != nil {
				return err
			}
			switch table {
			case "":
				continue
			case stashed, stashedReview:
				var set textSet
				if table == stashed {
					set, _, err = commentPieces(ctx, tx, id)
				} else {
					set, _, err = reviewPieces(ctx, tx, e)
				}
				if err != nil {
					return err
				}
				set.line = e.Line()
				texts = append(texts, set)
				continue
			case stashedTitle:
				if e.Kind != purgados.Summary {
					titles = append(titles, e)
					continue
				}
				set, _, err := summaryPieces(ctx, tx, e)
				if err != nil {
					return err
				}
				set.line = e.Line()
				texts = append(texts, set)
				continue
			case "snippets":
				snippets = append(snippets, snippet{e.Line(), id})
			case "users":
				people = append(people, snippet{e.Line(), id})
			case "issue_images", "wiki_images": // una exportación ya hecha la lleva dentro
				var project uuid.UUID
				if err := tx.QueryRow(ctx, `SELECT project_id FROM `+table+` WHERE id = $1`, id).Scan(&project); err != nil {
					return err
				}
				if err := expireExports(ctx, tx, project); err != nil {
					return err
				}
			}
			found[table] = append(found[table], id)
		}
		// Los fragmentos de una cuenta apartada van con ella.
		for _, a := range people {
			rows, err := tx.Query(ctx, `SELECT id FROM snippets WHERE owner_id = $1 OR created_by = $1`, a.id)
			if err != nil {
				return err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			if err != nil {
				return err
			}
			for _, id := range ids {
				found["snippets"] = append(found["snippets"], id)
				snippets = append(snippets, snippet{a.line, id})
			}
		}
		for _, set := range texts {
			if err := stashSet(ctx, tx, set); err != nil {
				return err
			}
		}
		for _, e := range titles {
			if e.Kind == purgados.Entered || e.Kind == purgados.Content {
				if err := stashPiece(ctx, tx, enteredCells, e.Line(), e.ID.String(), e.Project, nil); err != nil {
					return err
				}
				if err := expireExports(ctx, tx, e.Project); err != nil {
					return err
				}
				continue
			}
			title, err := quarantinedTitle(ctx, tx, e)
			if err != nil {
				return err
			}
			if title == "" || title == titleMark {
				continue
			}
			if err := stashPiece(ctx, tx, titleCells, e.Line(), title, e.Project, nil); err != nil {
				return err
			}
			if err := expireExports(ctx, tx, e.Project); err != nil {
				return err
			}
		}
		for _, f := range snippets {
			if err := stashPiece(ctx, tx, snippetCells, f.line, f.id.String(), nil, nil); err != nil {
				return err
			}
		}
		for _, a := range people {
			if err := stashPiece(ctx, tx, accountCells, a.line, a.id.String(), nil, nil); err != nil {
				return err
			}
		}
		for _, t := range quarantineTables {
			if t.name == stashed || t.name == stashedReview || t.name == stashedTitle {
				continue
			}
			ids := append([]uuid.UUID{}, found[t.name]...) // nunca nil: «= ANY(NULL)» no suelta nada
			if _, err := tx.Exec(ctx, `UPDATE `+t.name+` SET quarantined_at = NULL WHERE quarantined_at IS NOT NULL AND NOT id = ANY($1)`, ids); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE `+t.name+` SET quarantined_at = now() WHERE quarantined_at IS NULL AND id = ANY($1)`, ids); err != nil {
				return err
			}
		}
		return nil
	})
}

// QuarantineRow es una línea de la lista que tiene algo apartado.
type QuarantineRow struct {
	Line, Where, What string
	At                time.Time
	Account           bool // no se vuelve a eliminar desde aquí
}

var quarantineWhat = map[purgados.Kind]string{
	purgados.Account:        "cuenta dada de baja: no entra",
	purgados.Image:          "una imagen: no se sirve",
	purgados.Snippet:        "el fragmento entero: no se sirve",
	purgados.SnippetVersion: "una versión: el fragmento no se sirve",
	purgados.SnippetComment: "un comentario: el fragmento no se sirve",
	purgados.Comment:        "un comentario: proyecto cerrado",
	purgados.Version:        "un texto anterior: proyecto cerrado",
	purgados.IssueTitle:     "un título de issue: proyecto cerrado",
	purgados.ProposalTitle:  "un título de propuesta: proyecto cerrado",
	purgados.Review:         "el texto de una revisión: proyecto cerrado",
	purgados.Summary:        "el resumen de una revisión: proyecto cerrado",
	purgados.Content:        "los archivos de una propuesta: proyecto cerrado",
	purgados.Entered:        "la copia de lo que entró: proyecto cerrado",
	purgados.Run:            "una ejecución de tarea: proyecto cerrado",
	purgados.Report:         "un reporte de seguridad: proyecto cerrado",
	purgados.Question:       "una pregunta de un agente: proyecto cerrado",
}

// quarantined es lo que está apartado, para «Borrados restaurados».
func (s *Server) quarantined(ctx context.Context) ([]QuarantineRow, error) {
	pending, _, err := s.conv.Purged.Pending(ctx, s.q)
	if err != nil {
		return nil, err
	}
	var out []QuarantineRow
	for _, e := range pending {
		table, id, err := quarantineRow(ctx, s.pool, e)
		if err != nil {
			return nil, err
		}
		// Lo ya apartado sale como tal: vacío no se puede volver a comprobar.
		if (e.Kind == purgados.Comment || e.Kind == purgados.Version) && table != "" && table != stashed {
			var already bool
			if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM quarantine_stash WHERE line = $1)`, e.Line()).Scan(&already); err != nil {
				return nil, err
			}
			if already {
				table, id = stashed, e.ID
			}
		}
		i := slices.IndexFunc(quarantineTables, func(t struct{ name, label string }) bool { return t.name == table })
		if i < 0 {
			continue
		}
		row := QuarantineRow{Line: e.Line(), What: quarantineWhat[e.Kind], At: e.At, Account: e.Kind == purgados.Account}
		if table == stashed {
			row.What = "un comentario: apartado solo él, con sus copias"
		}
		if table == stashedReview {
			row.What = "el texto de una revisión: apartado solo él, con sus copias"
		}
		if table == stashedTitle {
			row.What = "un título: apartado solo él, con sus copias"
			if e.Kind == purgados.Entered {
				row.What = "la copia de lo que entró: apartada sola"
			}
			if e.Kind == purgados.Content {
				row.What = "los archivos de una propuesta: apartados solos"
			}
			if e.Kind == purgados.Summary {
				row.What = "el resumen de una revisión: apartado solo él, con sus copias"
			}
		}
		if err := s.pool.QueryRow(ctx, quarantineTables[i].label, id).Scan(&row.Where); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

// adminQuarantinePurge vuelve a eliminar lo marcado (campo «linea»). La primera vez enseña qué es y pide confirmarlo.
func (s *Server) adminQuarantinePurge(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := rls.Maintenance(r.Context(), "volver a eliminar lo que un respaldo trajo de vuelta")
	rows, err := s.quarantined(ctx)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	rows = slices.DeleteFunc(rows, func(q QuarantineRow) bool { return q.Account || !slices.Contains(r.PostForm["linea"], q.Line) })
	if len(rows) == 0 {
		s.finish(w, r, restoredPath, errString("Marca qué volver a eliminar."), "")
		return
	}
	if formVal(r, "confirmar") != "si" {
		s.render(w, r, http.StatusOK, quarantineConfirmPage(s.adminPage(w, r, u, "Borrados restaurados", "Borrados restaurados"), rows))
		return
	}
	if !s.requireConfirmed(w, r, u) {
		return
	}
	ctx = context.WithoutCancel(ctx) // cerrar la pestaña no corta el borrado a medias
	pending, _, err := s.conv.Purged.Pending(ctx, s.q)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	var chosen, rest []purgados.Entry
	for _, e := range pending {
		line := e.Line()
		if slices.ContainsFunc(rows, func(q QuarantineRow) bool { return q.Line == line }) {
			chosen = append(chosen, e)
		} else {
			rest = append(rest, e)
		}
	}
	if err := s.closeWhilePurging(ctx, chosen); err != nil {
		s.adminFail(w, r, err)
		return
	}
	if err := s.applyPurge(ctx, chosen); err != nil {
		s.adminFail(w, r, err)
		return
	}
	if err := s.quarantine(ctx, rest); err != nil {
		s.adminFail(w, r, err)
		return
	}
	s.tellUnapplied(ctx, rest)
	ev := audit.Event{Action: audit.RestorePurgeApplied, ResourceKind: "instance", IP: c.IP, Detail: map[string]any{"líneas": len(chosen)}}
	if err := audit.Write(ctx, s.q, ev.By(c.Actor)); err != nil {
		s.adminFail(w, r, err)
		return
	}
	s.finish(w, r, restoredPath, nil, "Eliminado otra vez.")
}
