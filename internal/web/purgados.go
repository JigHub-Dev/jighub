package web

// Lo ya eliminado para siempre no vuelve con un respaldo anterior: el arranque aplica la lista de internal/purgados antes de
// escuchar y de arrancar la cola, solo con la eliminación encendida (JIGHUB_PURGA=borrar). Con ella apagada no se elimina
// nada: se cuenta, se anota en el registro y se avisa a la administración. Ninguna petición llega aquí: estas funciones
// eliminan sin la segunda persona.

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

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/purgados"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

// ReapplyPurged vuelve a eliminar lo que la lista tiene y esta base no, si la eliminación está encendida; si no, no toca nada
// y avisa (tellUnapplied). Con error jighub no debe abrir: la lista está perdida, no se entiende o no se pudo aplicar.
// Repetirlo no hace nada.
func (s *Server) ReapplyPurged(ctx context.Context) error {
	ctx = rls.Maintenance(ctx, "volver a eliminar lo eliminado antes de abrir")
	pending, halves, err := s.conv.Purged.Pending(ctx, s.q)
	if err != nil {
		return err
	}
	if halves > 0 {
		slog.WarnContext(ctx, "lista de lo eliminado: hay líneas a medias, de eliminaciones que no llegaron a confirmarse; se ignoran", "líneas", halves)
	}
	// PurgeEnabled y no cfg.Purge: con «borrar» y sin la protección de lo que borró la moderación se queda en contar.
	if !s.conv.PurgeEnabled {
		s.tellUnapplied(ctx, pending)
		return nil
	}
	for _, e := range pending {
		if err := s.reapplyPurge(ctx, e); err != nil {
			return fmt.Errorf("no se pudo volver a eliminar «%s»: %w", e.Line(), err)
		}
		if err := s.q.InsertPurgedLine(ctx, e.Line()); err != nil {
			return err
		}
	}
	if len(pending) > 0 {
		slog.InfoContext(ctx, "lista de lo eliminado: aplicada a esta base", "líneas", len(pending))
	}
	s.tellUnapplied(ctx, nil)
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
	slog.WarnContext(ctx, "lista de lo eliminado: esta base tiene cosas anotadas como eliminadas y no se borra nada (JIGHUB_PURGA=contar); siguen guardadas y a la vista",
		"líneas", len(pending), "por_clase", counts)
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
		if err := s.q.InsertSecurityMail(ctx, store.InsertSecurityMailParams{UserID: id, Address: *u.Email,
			Subject: "jighub: hay cosas eliminadas sin aplicar a la base",
			Body: "La lista de lo eliminado tiene líneas que la base de esta instalación no ha aplicado (" + counts + "). Suele pasar al restaurar un respaldo anterior.\n\n" +
				"Con JIGHUB_PURGA=contar no se borra nada: lo que haya vuelto sigue guardado y a la vista. Mira el panel de administración.",
			Href: "/admin"}); err != nil {
			slog.ErrorContext(ctx, "lista de lo eliminado: no se pudo encolar el aviso", "error", err)
		}
	}
}

func (s *Server) reapplyPurge(ctx context.Context, e purgados.Entry) error {
	switch e.Kind {
	case purgados.Snippet, purgados.SnippetVersion, purgados.SnippetComment:
		return s.frags().Reapply(ctx, e) // sin proyecto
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
	case purgados.Run:
		if _, err := s.pool.Exec(ctx, `DELETE FROM task_runs WHERE project_id = $1 AND id = $2`, p.ID, e.ID); err != nil {
			return err
		}
		return tasks.RemoveRunFiles(s.cfg.DataDir, p.ID, e.ID)
	}
	return s.conv.ReapplyPurge(ctx, e)
}
