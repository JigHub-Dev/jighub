package onboarding

// Borrado programado (docs/diseno/borrado-programado.md): el proyecto queda archivado y se borra pasado DeletionGrace, salvo
// que se cancele. Programarlo pide lo mismo que borrar (dueño de la organización, persona, nombre escrito); cancelarlo, lo
// que archivar. Lo cumple el trabajo periódico, volviendo a mirar el permiso de quien lo pidió.

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// DeletionGrace es cuánto espera un borrado programado.
	DeletionGrace = 7 * 24 * time.Hour
	// deletionStale: el trabajo corre cada hora; una fila que no vio en este rato viene de un respaldo o de un servidor parado.
	deletionStale = 6 * time.Hour
	// deletionRetry: cuánto se espera para repetir un borrado que falló.
	deletionRetry = 6 * time.Hour

	ActDeletionScheduled = "project.deletion.scheduled"
	ActDeletionCancelled = "project.deletion.cancelled"
)

// ScheduledDeletion es el borrado pendiente de un proyecto. By es quien lo pidió.
type ScheduledDeletion struct {
	By          string
	WasArchived bool
	RequestedAt time.Time
	DeleteAt    time.Time
	Error       string
}

// inOrg es tx con la transacción a mano, para lo que aquí va en SQL.
func (s *Service) inOrg(ctx context.Context, org uuid.UUID, fn func(ctx context.Context, tx pgx.Tx, q *store.Queries) error) error {
	ctx = rls.WithOrg(ctx, org)
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", org.String()); err != nil {
		return err
	}
	if err := fn(ctx, tx, store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// PendingDeletion es el borrado programado de p, o nil si no hay. No mira permisos.
func (s *Service) PendingDeletion(ctx context.Context, p store.Project) (*ScheduledDeletion, error) {
	var d ScheduledDeletion
	err := s.Pool.QueryRow(rls.WithOrg(ctx, p.OrgID), `SELECT u.handle, d.was_archived, d.requested_at, d.delete_at, d.error
		FROM project_deletions d JOIN users u ON u.id = d.requested_by WHERE d.project_id = $1`, p.ID).
		Scan(&d.By, &d.WasArchived, &d.RequestedAt, &d.DeleteAt, &d.Error)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// PendingDeletions dice cuándo se borra cada proyecto de org que lo tiene programado. No mira permisos: quien llama enseña
// solo los proyectos que ya puede ver.
func (s *Service) PendingDeletions(ctx context.Context, org uuid.UUID) (map[uuid.UUID]time.Time, error) {
	rows, err := s.Pool.Query(rls.WithOrg(ctx, org), `SELECT d.project_id, d.delete_at FROM project_deletions d
		JOIN projects p ON p.id = d.project_id WHERE p.org_id = $1`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]time.Time{}
	for rows.Next() {
		var id uuid.UUID
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		out[id] = at
	}
	return out, rows.Err()
}

// mailOwners deja en la cola de correo un aviso a los dueños de org sobre su proyecto slug. path va detrás de la dirección del
// proyecto; vacío, el enlace es el de la organización (el proyecto ya no está).
func mailOwners(ctx context.Context, tx pgx.Tx, org uuid.UUID, slug string, what idioma.Texto, body textos.EntregaAFrase, path string) error {
	var owner string
	if err := tx.QueryRow(ctx, "SELECT slug FROM organizations WHERE id = $1", org).Scan(&owner); err != nil {
		return err
	}
	name, href := owner+"/"+slug, "/"+owner+"/"+slug+path
	if path == "" {
		href = "/" + owner
	}
	rows, err := tx.Query(ctx, `SELECT w.id, w.address, w.language FROM (
			SELECT u.id, u.language, COALESCE(NULLIF(u.email, ''), (SELECT e.email FROM account_emails e WHERE e.user_id = u.id ORDER BY e.verified_at DESC LIMIT 1),
				NULLIF(pr.email, ''), '') AS address
			FROM org_members m JOIN users u ON u.id = m.user_id LEFT JOIN notification_prefs pr ON pr.user_id = u.id
			WHERE m.org_id = $1 AND m.role = 'owner' AND u.kind = 'person' AND u.disabled_at IS NULL) w
		WHERE w.address <> ''`, org)
	if err != nil {
		return err
	}
	type ownerMail struct {
		ID                uuid.UUID
		Address, Language string
	}
	owners, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ownerMail])
	if err != nil {
		return err
	}
	for _, o := range owners {
		in := idioma.Con(ctx, o.Language) // cada dueño lo lee en su idioma
		if _, err := tx.Exec(ctx, "INSERT INTO security_mails (user_id, address, subject, body, href) VALUES ($1, $2, $3, $4, $5)",
			o.ID, o.Address, "jighub: "+name+" "+what.T(in), name+": "+body(in), href); err != nil {
			return err
		}
	}
	return nil
}

// deletionDone es lo que se cuenta a los dueños cuando el plazo venció y el proyecto se borró.
func deletionDone(ctx context.Context, res jigd.Deleted) string {
	msg := textos.EntregaABorradoHecho.T(ctx)
	switch {
	case res.Backup.Confirmed() && res.Backup.ExpiresMs > 0:
		msg += textos.EntregaABorradoRespaldo.T(ctx, time.UnixMilli(res.Backup.ExpiresMs).UTC().Format("2006-01-02"))
	case res.BackupSkipped != "":
		msg += textos.EntregaABorradoSinRespaldo.T(ctx)
	default:
		msg += textos.EntregaABorradoPregunta.T(ctx)
	}
	return msg
}

// ScheduleDelete deja p archivado y apuntado para borrarse. typed y seen son como en Delete.
func (s *Service) ScheduleDelete(ctx context.Context, c accounts.Caller, p store.Project, typed, seen string) (time.Time, error) {
	var none time.Time
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectDelete, authz.ProjectRes(p)) {
		return none, s.denied(ctx, c, p, authz.ProjectDelete)
	}
	if strings.TrimSpace(typed) != p.Slug {
		return none, textos.EntregaAConFrase(invalid("%s", textos.EntregaAEscribeNombre.T(textos.EntregaAES(), p.Slug)),
			func(ctx context.Context) string { return textos.EntregaAEscribeNombre.T(ctx, p.Slug) })
	}
	if seen == "" || p.JigdProjectID != nil && *p.JigdProjectID != seen {
		return none, textos.EntregaAConTexto(conflict("%s", textos.EntregaASinConfirmacion.En(idioma.ES)), textos.EntregaASinConfirmacion)
	}
	var at time.Time
	var archived *store.Project
	org := p.OrgID
	err := s.inOrg(ctx, org, func(in context.Context, tx pgx.Tx, q *store.Queries) error {
		var was bool
		if err := tx.QueryRow(in, "SELECT archived_at IS NOT NULL FROM projects WHERE id = $1 FOR UPDATE", p.ID).Scan(&was); err != nil {
			return err
		}
		err := tx.QueryRow(in, `INSERT INTO project_deletions (project_id, requested_by, jig_id, was_archived, delete_at)
			VALUES ($1, $2, $3, $4, now() + make_interval(secs => $5)) ON CONFLICT (project_id) DO NOTHING RETURNING delete_at`,
			p.ID, c.Actor.ID, seen, was, DeletionGrace.Seconds()).Scan(&at)
		if errors.Is(err, pgx.ErrNoRows) {
			return textos.EntregaAConFrase(conflict("%s", textos.EntregaAYaProgramado.T(textos.EntregaAES(), p.Slug)),
				func(ctx context.Context) string { return textos.EntregaAYaProgramado.T(ctx, p.Slug) })
		}
		if err != nil {
			return err
		}
		if !was {
			by := c.Actor.ID
			out, err := q.ArchiveProject(in, store.ArchiveProjectParams{ID: p.ID, ArchivedBy: &by})
			if err != nil {
				return err
			}
			archived = &out
		}
		body := func(ctx context.Context) string {
			return textos.EntregaACorreoProgramado.T(ctx, c.Actor.Handle, at.UTC().Format("2006-01-02 15:04"))
		}
		if err := mailOwners(in, tx, org, p.Slug, textos.EntregaASeVaABorrar, body, "/ajustes/borrado-programado"); err != nil {
			return err
		}
		return audit.Write(in, q, audit.Event{OrgID: &org, Action: ActDeletionScheduled, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"se_borra": at.UTC().Format(time.RFC3339)}}.By(c.Actor))
	})
	if err != nil {
		return none, err
	}
	if archived != nil {
		hechos.Anotar(ctx, s.Q, *archived, hechos.Archived, c.Actor, nil)
	}
	return at, nil
}

// CancelDelete anula el borrado programado y deja el proyecto como estaba: reabierto, si no estaba ya archivado al programarlo.
func (s *Service) CancelDelete(ctx context.Context, c accounts.Caller, p store.Project) error {
	if !s.Authz.Can(ctx, c.Actor, authz.ProjectArchive, authz.ProjectRes(p)) {
		return s.denied(ctx, c, p, authz.ProjectArchive)
	}
	var reopened *store.Project
	org := p.OrgID
	err := s.inOrg(ctx, org, func(in context.Context, tx pgx.Tx, q *store.Queries) error {
		var was bool
		err := tx.QueryRow(in, "DELETE FROM project_deletions WHERE project_id = $1 RETURNING was_archived", p.ID).Scan(&was)
		if errors.Is(err, pgx.ErrNoRows) {
			return textos.EntregaAConFrase(conflict("%s", textos.EntregaANoProgramado.T(textos.EntregaAES(), p.Slug)),
				func(ctx context.Context) string { return textos.EntregaANoProgramado.T(ctx, p.Slug) })
		}
		if err != nil {
			return err
		}
		if !was {
			out, err := q.UnarchiveProject(in, p.ID)
			if err == nil {
				reopened = &out
				if err := q.ResetProposalStaleNotices(in, p.ID); err != nil {
					return err
				}
			} else if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		return audit.Write(in, q, audit.Event{OrgID: &org, Action: ActDeletionCancelled, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP}.By(c.Actor))
	})
	if err != nil {
		return err
	}
	if reopened != nil {
		hechos.Anotar(ctx, s.Q, *reopened, hechos.Reopened, c.Actor, nil)
	}
	return nil
}

type dueDeletion struct {
	project, by uuid.UUID
	jigID       string
}

// RunDueDeletions cumple los borrados vencidos y devuelve cuántos proyectos borró. Una fila que el trabajo no había visto en
// horas no se cumple: se aplaza DeletionGrace, para que un respaldo restaurado no borre lo que ya se había cancelado.
func (s *Service) RunDueDeletions(ctx context.Context) (int, error) {
	all := rls.Maintenance(ctx, "borrados programados de cualquier organización") // idioma: no (registro o guardado)
	stale, err := s.Pool.Exec(all, `UPDATE project_deletions SET delete_at = now() + make_interval(secs => $1),
			error = 'Se aplazó: el servidor estuvo parado o se restauró un respaldo.'
		WHERE delete_at <= now() AND seen_at < now() - make_interval(secs => $2)`, DeletionGrace.Seconds(), deletionStale.Seconds())
	if err != nil {
		return 0, err
	}
	if n := stale.RowsAffected(); n > 0 {
		slog.Warn("borrados programados aplazados: no se habían visto en horas", "proyectos", n)
	}
	if _, err := s.Pool.Exec(all, "UPDATE project_deletions SET seen_at = now()"); err != nil {
		return 0, err
	}
	rows, err := s.Pool.Query(all, `SELECT project_id, requested_by, jig_id FROM project_deletions WHERE delete_at <= now()
		ORDER BY delete_at LIMIT 20`)
	if err != nil {
		return 0, err
	}
	var due []dueDeletion
	for rows.Next() {
		var d dueDeletion
		if err := rows.Scan(&d.project, &d.by, &d.jigID); err != nil {
			rows.Close()
			return 0, err
		}
		due = append(due, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	done := 0
	for _, d := range due {
		ok, err := s.runDeletion(all, d)
		if err != nil {
			// En la página solo sale lo que ya estaba escrito para una persona; el detalle va al registro.
			shown, said := "No se pudo borrar; se volverá a intentar.", (*accounts.Error)(nil) // idioma: no (registro o guardado)
			if errors.As(err, &said) {
				shown = said.Msg
			}
			slog.Warn("borrado programado: no se pudo cumplir; se repetirá", "proyecto", d.project, "error", err)
			if _, uerr := s.Pool.Exec(all, "UPDATE project_deletions SET error = $2, delete_at = now() + make_interval(secs => $3) WHERE project_id = $1",
				d.project, shown, deletionRetry.Seconds()); uerr != nil {
				return done, uerr
			}
			continue
		}
		if ok {
			done++
		}
	}
	return done, nil
}

// runDeletion borra un proyecto vencido. false sin error: la fila se anuló y el proyecto sigue.
func (s *Service) runDeletion(ctx context.Context, d dueDeletion) (bool, error) {
	p, err := s.Q.GetProjectByID(ctx, d.project)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Sin permiso hoy (o ya no está archivado) no se borra: la programación se anula y el proyecto queda como está.
	why := s.Authz.Recheck(ctx, &d.by, authz.ProjectDelete, authz.ProjectRes(p))
	if why != nil && !errors.Is(why, authz.ErrRevoked) {
		return false, why
	}
	if why != nil || !p.ArchivedAt.Valid {
		reason := textos.EntregaAReabierto.En(idioma.ES)
		said := textos.EntregaAFrase(textos.EntregaAReabierto.T)
		if why != nil {
			reason = why.Error()
			said = func(ctx context.Context) string { return textos.EntregaAMensaje(ctx, why) }
		}
		err := s.inOrg(ctx, p.OrgID, func(in context.Context, tx pgx.Tx, q *store.Queries) error {
			if _, err := tx.Exec(in, "DELETE FROM project_deletions WHERE project_id = $1", p.ID); err != nil {
				return err
			}
			body := func(ctx context.Context) string { return textos.EntregaAVencioSinBorrar.T(ctx, said(ctx)) }
			if err := mailOwners(in, tx, p.OrgID, p.Slug, textos.EntregaANoSeBorro, body, "/ajustes/borrado-programado"); err != nil {
				return err
			}
			return audit.Write(in, q, audit.Event{OrgID: &p.OrgID, ActorKind: "system", OnBehalfOf: &d.by, Action: ActDeletionCancelled,
				ResourceKind: "project", ResourceID: p.Slug, Detail: map[string]any{"motivo": reason}})
		})
		return false, err
	}
	u, err := s.Q.GetUser(ctx, d.by)
	if err != nil {
		return false, err
	}
	res, err := s.Delete(ctx, accounts.Caller{Actor: authz.ActorOf(u)}, p, p.Slug, d.jigID)
	if err != nil {
		return false, err
	}
	// Ya está borrado: que el aviso no salga no lo deshace ni hace repetirlo.
	if err := s.inOrg(ctx, p.OrgID, func(in context.Context, tx pgx.Tx, _ *store.Queries) error {
		return mailOwners(in, tx, p.OrgID, p.Slug, textos.EntregaASeBorro, func(ctx context.Context) string { return deletionDone(ctx, res) }, "")
	}); err != nil {
		slog.Warn("borrado programado: cumplido, sin poder avisar a los dueños", "proyecto", p.ID, "error", err)
	}
	return true, nil
}
