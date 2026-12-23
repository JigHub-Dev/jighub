package web

// Lo anotado como eliminado que una restauración trajo de vuelta y no se ha borrado (con JIGHUB_PURGA=contar, todo; con
// «borrar», las cuentas) queda en cuarentena: una marca quarantined_at que no destruye nada, se recalcula en cada arranque
// desde la lista y se quita sola cuando deja de estar pendiente. La cuenta no abre sesión ni le sirven sus sesiones, tokens ni
// autorizaciones; la imagen (de un issue o de la wiki) y el fragmento no se sirven; y un texto de un proyecto, una ejecución o
// un reporte de seguridad cierran el proyecto entero (authz.Resource Closed), porque sus copias (actividad, avisos,
// exportaciones, registros) no se pueden filtrar una a una. Quien administra lo ve en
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

// quarantineTables son las tablas con quarantined_at, y cómo se le nombra a quien administra una fila de cada una.
var quarantineTables = []struct{ name, label string }{
	{"users", `SELECT '@' || handle FROM users WHERE id = $1`},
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
			AND CASE $3::text WHEN 'body' THEN body_purged_at IS NULL AND body <> '' ELSE resolution_purged_at IS NULL AND resolution <> '' END`,
			[]any{e.ID, e.Project, e.Field}
	case purgados.Summary:
		return "projects", `SELECT project_id FROM conv_events WHERE project_id = $1 AND subject_kind = 'land' AND subject_key = $2
			AND kind = 'review_submitted' AND created_at = $3 AND coalesce(data->>'body', '') <> '' LIMIT 1`,
			[]any{e.Project, strconv.FormatInt(e.Number, 10), e.From}
	case purgados.Content, purgados.Entered:
		return "projects", `SELECT p.project_id FROM proposal_revisions v JOIN proposals p ON p.id = v.proposal_id
			WHERE v.id = $1 AND p.project_id = $2`, []any{e.ID, e.Project}
	case purgados.Run:
		return "projects", `SELECT project_id FROM task_runs WHERE id = $1 AND project_id = $2`, []any{e.ID, e.Project}
	case purgados.Report:
		return "projects", `SELECT project_id FROM security_reports WHERE id = $1 AND project_id = $2`, []any{e.ID, e.Project}
	}
	return "", "", nil
}

type rowQuerier interface {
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
	return table, id, err
}

// quarantine deja apartado exactamente lo de pending: marca lo que falta y suelta lo demás.
func (s *Server) quarantine(ctx context.Context, pending []purgados.Entry) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		found := map[string][]uuid.UUID{}
		for _, e := range pending {
			table, id, err := quarantineRow(ctx, tx, e)
			if err != nil {
				return err
			}
			if table != "" {
				found[table] = append(found[table], id)
			}
		}
		for _, t := range quarantineTables {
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
		i := slices.IndexFunc(quarantineTables, func(t struct{ name, label string }) bool { return t.name == table })
		if i < 0 {
			continue
		}
		row := QuarantineRow{Line: e.Line(), What: quarantineWhat[e.Kind], At: e.At, Account: e.Kind == purgados.Account}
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
