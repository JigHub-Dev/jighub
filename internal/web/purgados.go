package web

// Lo ya eliminado para siempre no vuelve con un respaldo anterior: el arranque aplica la lista de internal/purgados antes de
// escuchar y de arrancar la cola, solo con la eliminación encendida (JIGHUB_PURGA=borrar). Con ella apagada no se elimina
// nada: queda en cuarentena (cuarentena.go), se anota en el registro y se avisa a la administración. Ninguna petición llega
// aquí: estas funciones eliminan sin la segunda persona.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/purgados"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// ReapplyPurged vuelve a eliminar lo que la lista tiene y esta base no, si la eliminación está encendida. Lo que no elimina
// (todo, con ella apagada; las cuentas, siempre) lo pone en cuarentena y avisa. Con error jighub no debe abrir: la lista está
// perdida, no se entiende, o no se pudo aplicar ni apartar. Repetirlo no hace nada.
func (s *Server) ReapplyPurged(ctx context.Context) error {
	ctx = rls.Maintenance(ctx, "volver a eliminar lo eliminado antes de abrir") // idioma: no, registro del servidor
	pending, halves, err := s.conv.Purged.Pending(ctx, s.q)
	if err != nil {
		return err
	}
	if halves > 0 {
		slog.WarnContext(ctx, "lista de lo eliminado: hay líneas a medias, de eliminaciones que no llegaron a confirmarse; se ignoran", "líneas", halves)
	}
	// Los proyectos no se borran al arrancar, se cierran: por eso van con la eliminación encendida o apagada.
	if pending, err = s.keepClosed(ctx, pending); err != nil {
		return fmt.Errorf("no se pudieron cerrar los proyectos borrados que volvieron: %w", err) // idioma: no, registro del servidor
	}
	// PurgeEnabled y no cfg.Purge: con «borrar» y sin la protección de lo que borró la moderación se queda en contar.
	left := pending
	if s.conv.PurgeEnabled {
		var content []purgados.Entry
		left = nil
		for _, e := range pending {
			if e.Kind == purgados.Account {
				left = append(left, e)
			} else {
				content = append(content, e)
			}
		}
		if err := s.applyPurge(ctx, content); err != nil {
			return err
		}
	}
	if err := s.quarantine(ctx, left); err != nil {
		return fmt.Errorf("no se pudo apartar lo eliminado que volvió: %w", err) // idioma: no, registro del servidor
	}
	s.tellUnapplied(ctx, left)
	return nil
}

// applyPurge vuelve a eliminar entries y las da por hechas. No admite cuentas.
func (s *Server) applyPurge(ctx context.Context, entries []purgados.Entry) error {
	// Lo apartado de estos comentarios vuelve a su sitio antes de eliminarlo (se elimina por su texto) y sus citas se quitan
	// (cuarentena_citas.go). Lo que no vuelva se descarta después.
	lines, comments := []string{}, []uuid.UUID{}
	var reviews []purgados.Entry
	for _, e := range entries {
		lines = append(lines, e.Line())
		if e.Kind == purgados.Review || e.Kind == purgados.Summary {
			reviews = append(reviews, e)
		}
		if e.Kind == purgados.Comment || e.Kind == purgados.Version {
			comments = append(comments, e.ID)
		}
	}
	if err := s.releaseForPurge(ctx, lines, comments, reviews); err != nil {
		return err
	}
	for _, e := range entries {
		if err := s.reapplyPurge(ctx, e); err != nil {
			return fmt.Errorf("no se pudo volver a eliminar «%s»: %w", e.Line(), err) // idioma: no, registro del servidor
		}
		if err := s.q.InsertPurgedLine(ctx, e.Line()); err != nil {
			return err
		}
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM quarantine_stash WHERE line = ANY ($1) OR line = $3 AND comment_id = ANY ($2)`, lines, comments, heldQuote); err != nil {
		return err
	}
	if len(entries) > 0 {
		slog.InfoContext(ctx, "lista de lo eliminado: aplicada a esta base", "líneas", len(entries)) // idioma: no, registro del servidor
	}
	return nil
}

// unappliedKey es el ajuste de la instalación con lo anotado como eliminado que esta base no ha aplicado: «huella recuento»,
// o vacío. Lo enseña el panel de administración.
const unappliedKey = "purga.sin_aplicar"

// unappliedSummary es el valor de unappliedKey para pending: la huella de sus líneas y cuántas hay de cada clase. Sin
// identificadores ni texto.
func unappliedSummary(pending []purgados.Entry) (value, counts string) {
	if len(pending) == 0 {
		return "", ""
	}
	n := map[purgados.Kind]int{}
	lines := make([]string, len(pending))
	for i, e := range pending {
		n[e.Kind]++
		lines[i] = e.Line()
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	var parts []string
	for kind, c := range n {
		parts = append(parts, string(kind)+": "+strconv.Itoa(c))
	}
	slices.Sort(parts)
	counts = strings.Join(parts, ", ")
	return hex.EncodeToString(sum[:8]) + " " + counts, counts
}

// tellUnapplied deja en el registro y en el panel de administración lo que está anotado y sin aplicar, y escribe a quien
// administra una vez por cambio, no en cada arranque. Con pending vacío retira el aviso. Que el aviso falle no impide abrir.
func (s *Server) tellUnapplied(ctx context.Context, pending []purgados.Entry) {
	value, counts := unappliedSummary(pending)
	if value == "" {
		if _, err := s.pool.Exec(ctx, `UPDATE instance_settings SET value = '', updated_at = now() WHERE key = $1 AND value <> ''`, unappliedKey); err != nil {
			slog.ErrorContext(ctx, "lista de lo eliminado: no se pudo retirar el aviso", "error", err)
		}
		return
	}
	slog.WarnContext(ctx, "lista de lo eliminado: esta base tiene cosas anotadas como eliminadas que no se han borrado; las que están quedan en cuarentena",
		"líneas", len(pending), "por_clase", counts) // idioma: no, registro del servidor
	tag, err := s.pool.Exec(ctx, `INSERT INTO instance_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = now() WHERE instance_settings.value <> excluded.value`, unappliedKey, value)
	if err != nil {
		slog.ErrorContext(ctx, "lista de lo eliminado: no se pudo anotar el aviso", "error", err)
		return
	}
	if tag.RowsAffected() == 0 {
		return
	}
	admins, err := s.q.ListActiveInstanceAdmins(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "lista de lo eliminado: no se pudo avisar a la administración", "error", err)
		return
	}
	for _, id := range admins {
		u, err := s.q.GetUser(ctx, id)
		if err != nil || u.Email == nil || *u.Email == "" {
			continue
		}
		mctx := idioma.Con(ctx, u.Language)
		if err := s.q.InsertSecurityMail(ctx, store.InsertSecurityMailParams{UserID: id, Address: *u.Email,
			Subject: textos.OrgFPurgeMailSubject.T(mctx),
			Body:    textos.OrgFPurgeMailBody.T(mctx, counts),
			Href:    "/admin"}); err != nil {
			slog.ErrorContext(ctx, "lista de lo eliminado: no se pudo encolar el aviso", "error", err)
		}
	}
}

// keepClosed cierra los proyectos borrados que volvieron y da por atendidas sus líneas y las de clases retiradas. Devuelve las
// demás de pending: ni unas ni otras entran en el recuento de lo que está sin aplicar.
func (s *Server) keepClosed(ctx context.Context, pending []purgados.Entry) (rest []purgados.Entry, err error) {
	if err := s.closeRestored(ctx); err != nil {
		return nil, err
	}
	for _, e := range pending {
		switch e.Kind {
		case purgados.ProjectGone:
		case purgados.RetiredSnippet, purgados.RetiredSnippetVersion, purgados.RetiredSnippetComment:
			// Lo que sus avisos tuvieran apartado no vuelve.
			if _, err := s.pool.Exec(ctx, `DELETE FROM quarantine_stash WHERE line = $1`, e.Line()); err != nil {
				return nil, err
			}
		case purgados.ProjectKept:
			if err := s.noteProjectKept(ctx, e); err != nil {
				return nil, err
			}
		default:
			rest = append(rest, e)
			continue
		}
		if err := s.q.InsertPurgedLine(ctx, e.Line()); err != nil {
			return nil, err
		}
	}
	return rest, nil
}

// closeRestored cierra los proyectos borrados del todo que un respaldo trajo de vuelta, salvo los salvados: no se borra nada
// hasta que quien administra lo confirme (borrados_restaurados.go). Se miran todos en cada arranque, no solo los de líneas nuevas
// para la base.
func (s *Server) closeRestored(ctx context.Context) error {
	if s.conv.Purged == nil {
		return nil
	}
	entries, _, err := s.conv.Purged.Read()
	if err != nil {
		return err
	}
	closed := 0
	for _, g := range purgados.Projects(entries) {
		p, err := s.q.ProjectByID(ctx, g.Project)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		octx := rls.WithOrg(ctx, p.OrgID)
		if g.KeptBy != "" { // el respaldo lo guardó cerrado y ahora se salvó
			if p.RestoreClosedAt.Valid {
				if _, err := s.q.ReopenRestoredProject(octx, p.ID); err != nil {
					return err
				}
			}
			continue
		}
		closed++
		if p.RestoreClosedAt.Valid {
			continue
		}
		rows, err := s.q.ListProjectsByJigdName(ctx, p.JigdProject)
		if err != nil {
			return err
		}
		taken := slices.ContainsFunc(rows, func(o store.Project) bool { return o.ID != p.ID && !o.RestoreClosedAt.Valid })
		n, err := s.q.CloseRestoredProject(octx, store.CloseRestoredProjectParams{ID: p.ID, Taken: taken})
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("el proyecto %s sigue abierto", p.ID) // idioma: no, registro del servidor
		}
		if err := audit.Record(octx, s.q, audit.Event{OrgID: &p.OrgID, ActorKind: "system", Action: audit.ProjectRestoreClosed, ResourceKind: "project", ResourceID: p.Slug}); err != nil {
			slog.ErrorContext(ctx, "auditoría: no se pudo registrar", "acción", audit.ProjectRestoreClosed, "error", err)
		}
	}
	if closed > 0 {
		slog.WarnContext(ctx, "restaurado: hay proyectos borrados del todo que volvieron y están cerrados; decídelo en "+vbase.RestoredPath, "proyectos", closed)
	}
	return nil
}

// noteProjectKept deja en la auditoría quién salvó un proyecto al restaurar. El nombre es el que escribió en la terminal.
func (s *Server) noteProjectKept(ctx context.Context, e purgados.Entry) error {
	ev := audit.Event{ActorKind: "system", Action: audit.ProjectRestoreKept, ResourceKind: "project", ResourceID: e.Project.String(),
		Detail: map[string]any{"salvado_por": e.By}}
	p, err := s.q.ProjectByID(ctx, e.Project)
	switch {
	case errors.Is(err, pgx.ErrNoRows): // restaurado sin la base
	case err != nil:
		return err
	default:
		ctx, ev.OrgID, ev.ResourceID = rls.WithOrg(ctx, p.OrgID), &p.OrgID, p.Slug
	}
	return audit.Write(ctx, s.q, ev)
}

func (s *Server) reapplyPurge(ctx context.Context, e purgados.Entry) error {
	switch e.Kind {
	case purgados.Image:
		if _, err := s.pool.Exec(ctx, `DELETE FROM wiki_images WHERE id = $1`, e.ID); err != nil {
			return err
		}
		return s.q.DeleteIssueImage(ctx, e.ID) // solo su identificador, esté hoy en el proyecto que esté
	}
	p, err := s.q.ProjectByID(ctx, e.Project)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // en esta base no está: un respaldo anterior al proyecto, o la lista de otra instalación
	}
	if err != nil {
		return err
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	switch e.Kind {
	case purgados.IssueTitle:
		return s.issues.ReapplyTitle(ctx, conv.Project{ID: p.ID, OrgID: p.OrgID, Slug: p.Slug}, e)
	case purgados.ProposalTitle:
		return s.props.ReapplyTitle(ctx, p, e)
	case purgados.Content, purgados.Entered:
		return s.props.ReapplyContent(ctx, e)
	case purgados.Report:
		_, err := s.pool.Exec(ctx, `DELETE FROM security_reports WHERE project_id = $1 AND id = $2`, p.ID, e.ID)
		return err
	case purgados.Question:
		if _, err := s.pool.Exec(ctx, `DELETE FROM notifications WHERE project_id = $1 AND kind = 'pregunta' AND subject = 'pregunta ' || $2::text`, p.ID, e.ID.String()); err != nil {
			return err
		}
		_, err := s.pool.Exec(ctx, `DELETE FROM agent_questions WHERE project_id = $1 AND id = $2`, p.ID, e.ID)
		return err
	case purgados.Run:
		if _, err := s.pool.Exec(ctx, `DELETE FROM task_runs WHERE project_id = $1 AND id = $2`, p.ID, e.ID); err != nil {
			return err
		}
		return tasks.RemoveRunFiles(s.cfg.DataDir, p.ID, e.ID)
	}
	return s.conv.ReapplyPurge(ctx, e)
}

// deletedInJig son los nombres que hoy tienen en jig proyectos borrados del todo y no salvados.
func (s *Server) deletedInJig(ctx context.Context) ([]string, error) {
	if s.conv.Purged == nil {
		return nil, nil
	}
	entries, _, err := s.conv.Purged.Read()
	if err != nil {
		return nil, err
	}
	gone := map[string]bool{}
	for _, g := range purgados.Projects(entries) {
		if g.JigID != "" {
			gone[g.JigID] = true
		}
	}
	for _, g := range purgados.Projects(entries) { // uno salvado manda sobre las otras filas del mismo proyecto de jig
		if g.KeptBy != "" {
			delete(gone, g.JigID)
		}
	}
	if len(gone) == 0 {
		return nil, nil
	}
	_, ids, err := s.jd.ProjectIDs(ctx)
	if err != nil {
		return nil, err
	}
	var names []string
	for n, id := range ids {
		if gone[id] {
			names = append(names, n)
		}
	}
	return names, nil
}
