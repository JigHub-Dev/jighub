package espacio

// Las copias de proyectos borrados. jig las guarda un tiempo, no sabe de quién eran y las nombra solo por el proyecto, que otra
// persona puede volver a crear. jighub anota antes de borrar quién la pagará (la dueña en ese momento, ligada al id del proyecto)
// y, con lo que contesta `project_delete`, cuánto ocupa y cuándo caduca. Nunca se casa por fecha ni por cercanía: se cobra solo
// la copia confirmada, y deja de cobrarse si jig ya no lista una con ese nombre y esa caducidad. Lo que no se sabe de quién es
// no lo paga nadie y lo ve la administración.

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// backupLister es el jig que sabe decir qué copias guarda (*jigd.Client).
type backupLister interface {
	DeleteBackups(ctx context.Context) ([]jigd.DeleteBackup, bool, error)
}

// pendingForget es cuánto se guarda una anotación que jig nunca confirmó.
const pendingForget = 31 * 24 * time.Hour

// copyKey identifica una copia en lo que lista jig.
type copyKey struct {
	project   string
	expiresMs int64
}

// ExpectCopy anota quién pagará la copia de p, antes de pedir el borrado. fresh false: ya estaba anotado de un intento anterior.
func (s *Service) ExpectCopy(ctx context.Context, p store.Project) (note store.DeletedBackup, fresh bool, err error) {
	ctx = cross(ctx)
	o, err := s.OwnerOf(ctx, p.OrgID)
	if err != nil {
		return note, false, err
	}
	_, uerr := s.jig.Usage(ctx, p.JigdProject) // si jig no lo dice, sigue pagando quien lo pidió primero
	row, err := store.New(s.pool).ExpectDeletedBackup(ctx, store.ExpectDeletedBackupParams{
		ProjectID: p.ID, OrgID: p.OrgID, JigdProject: p.JigdProject, OwnerKind: o.Kind(), OwnerID: o.ID, JigHasIt: uerr == nil})
	return store.DeletedBackup{ID: row.ID, ProjectID: row.ProjectID, OrgID: row.OrgID, JigdProject: row.JigdProject,
		OwnerKind: row.OwnerKind, OwnerID: row.OwnerID}, row.Fresh, err
}

// ConfirmCopy anota lo que jig dice haber guardado de note (lo que devolvió ExpectCopy), aunque otra petición lo haya quitado.
func (s *Service) ConfirmCopy(ctx context.Context, note store.DeletedBackup, bytes, expiresMs int64) error {
	return store.New(s.pool).ConfirmDeletedBackup(cross(ctx), store.ConfirmDeletedBackupParams{
		ID: note.ID, ProjectID: note.ProjectID, OrgID: note.OrgID, JigdProject: note.JigdProject, OwnerKind: note.OwnerKind,
		OwnerID: note.OwnerID, Bytes: max(bytes, 0), ExpiresMs: expiresMs})
}

// DropCopy quita la anotación que jig no ha confirmado: se negó a borrar, no le llegó la petición o no guardó copia.
func (s *Service) DropCopy(ctx context.Context, id uuid.UUID) error {
	return store.New(s.pool).DropDeletedBackup(cross(ctx), id)
}

// reconcileCopies deja de cobrar lo caducado y lo que jig ya no tiene, con una sola pregunta por todas las copias.
func (s *Service) reconcileCopies(ctx context.Context) error {
	ctx = cross(ctx)
	q := store.New(s.pool)
	rows, err := q.ListDeletedBackups(ctx) // antes de preguntar: lo confirmado aquí ya está en jig
	if err != nil || len(rows) == 0 {
		return err
	}
	var listed map[copyKey]int64 // nil: este jigd no las informa o no contestó
	var asked error
	if j, ok := s.jig.(backupLister); ok {
		copies, known, err := j.DeleteBackups(ctx)
		asked = err
		if err == nil && known {
			listed = map[copyKey]int64{}
			for _, c := range copies {
				if c.ExpiresMs != nil {
					listed[copyKey{c.Project, *c.ExpiresMs}] = c.Bytes
				}
			}
		}
	}
	now := s.now()
	for _, r := range rows {
		var err error
		switch {
		case r.ExpiresMs == nil:
			if now.Sub(r.RequestedAt.Time) > pendingForget {
				err = q.DropDeletedBackup(ctx, r.ID)
			}
		case *r.ExpiresMs <= now.UnixMilli():
			err = q.ForgetDeletedBackup(ctx, store.ForgetDeletedBackupParams{ID: r.ID, ExpiresMs: *r.ExpiresMs})
		case listed != nil:
			bytes, there := listed[copyKey{r.JigdProject, *r.ExpiresMs}]
			switch {
			case !there:
				err = q.ForgetDeletedBackup(ctx, store.ForgetDeletedBackupParams{ID: r.ID, ExpiresMs: *r.ExpiresMs})
			case bytes != *r.Bytes:
				err = q.ResizeDeletedBackup(ctx, store.ResizeDeletedBackupParams{ID: r.ID, Bytes: max(bytes, 0), ExpiresMs: *r.ExpiresMs})
			}
		}
		if err != nil {
			slog.WarnContext(ctx, "espacio: no se pudo anotar una copia", "proyecto", r.JigdProject, "error", err)
		}
	}
	return asked
}

// UnclaimedCopies son las copias que jig guarda y que no paga nadie, para la administración. known false: el jigd no las informa.
func (s *Service) UnclaimedCopies(ctx context.Context) (copies []jigd.DeleteBackup, known bool, err error) {
	j, ok := s.jig.(backupLister)
	if !ok {
		return nil, false, nil
	}
	all, known, err := j.DeleteBackups(ctx)
	if err != nil || !known {
		return nil, known, err
	}
	rows, err := store.New(s.pool).ListPaidDeletedBackups(cross(ctx))
	if err != nil {
		return nil, known, err
	}
	paid := map[copyKey]bool{}
	for _, r := range rows {
		paid[copyKey{r.JigdProject, *r.ExpiresMs}] = true
	}
	return slices.DeleteFunc(all, func(c jigd.DeleteBackup) bool { return c.ExpiresMs != nil && paid[copyKey{c.Project, *c.ExpiresMs}] }), true, nil
}
