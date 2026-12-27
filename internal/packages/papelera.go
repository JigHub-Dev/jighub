package packages

// Lo que un agente quita de un paquete, y lo que sobra de «conservar las últimas» al publicar, va a la papelera del proyecto
// (internal/papelera), porque borrar un archivo no tiene vuelta. La versión conserva su fila y su archivo: quien la nombra por su número o por su etiqueta la sigue bajando, el índice
// de npm la marca como `deprecated` para que no se elija de nuevas y `latest` pasa a otra. El número sigue gastado. No cuenta
// para «conservar las últimas», así que nada la borra sola; restaurada y sin etiqueta, vuelve a contar.

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/papelera"
	"jighub/internal/store"
)

// trashed es lo que la entrada de la papelera recuerda.
type trashed struct {
	Version uuid.UUID `json:"version_id"`
	// LatestTo: a qué versión pasó `latest` al quitar esta. Vuelve solo si sigue allí.
	LatestTo uuid.UUID `json:"latest_to"`
}

// liveVersions son las que se pueden ofrecer, la más nueva primero.
func liveVersions(ctx context.Context, tx pgx.Tx, pkg uuid.UUID) ([]idVersion, error) {
	rows, err := tx.Query(ctx, `SELECT id, version FROM package_versions WHERE package_id = $1 AND retracted_at IS NULL AND trashed_at IS NULL
		ORDER BY published_at DESC`, pkg)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[idVersion])
}

// trash manda una versión vigente a la papelera. Repetirlo no hace nada.
func (s *Service) trash(ctx context.Context, p store.Project, pkg Package, version, by string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var d trashed
	var already bool
	err = tx.QueryRow(ctx, `SELECT id, trashed_at IS NOT NULL FROM package_versions
		WHERE package_id = $1 AND version = $2 AND retracted_at IS NULL FOR UPDATE`, pkg.ID, version).Scan(&d.Version, &already)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(404, "not_found", "No hay una versión vigente %s.", clip(version)) // idioma: no, va al cliente de paquetes
	}
	if err != nil || already {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE package_versions SET trashed_at = now() WHERE id = $1`, d.Version); err != nil {
		return err
	}
	left, err := liveVersions(ctx, tx, pkg.ID)
	if err != nil {
		return err
	}
	// Sin otra que ofrecer, `latest` se queda donde está: quien instala sin número no se queda sin nada.
	if best, ok := newest(pkg.Format, left); ok && formats[pkg.Format].autoLatest {
		res, err := tx.Exec(ctx, `UPDATE package_tags SET version_id = $3 WHERE package_id = $1 AND version_id = $2 AND tag = 'latest'`, pkg.ID, d.Version, best)
		if err != nil {
			return err
		}
		if res.RowsAffected() > 0 {
			d.LatestTo = best
		}
	}
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO trash_entries (org_id, project_id, kind, name, data, removed_by) VALUES ($1, $2, $3, $4, $5::jsonb, $6)`,
		p.OrgID, p.ID, string(papelera.PackageVersion), pkg.Name+"@"+version+" ("+pkg.Format+")", string(data), by); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE packages SET rev = rev + 1, updated_at = now() WHERE id = $1`, pkg.ID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if s.OnRetract != nil {
		s.OnRetract(ctx, p, pkg, version, by)
	}
	return nil
}

// Trash manda una versión a la papelera y Untrash la saca: lo que hacen `cargo yank` y `yank --undo`. Quién puede lo
// comprueba quien llama.
func (s *Service) Trash(ctx context.Context, p store.Project, pkg Package, version, by string) error {
	defer s.lock(pkg.OrgID, pkg.Format, pkg.Name)()
	return s.drop(ctx, p, pkg, version, by, false)
}

// Untrash no hace nada con una versión que no está en la papelera.
func (s *Service) Untrash(ctx context.Context, p store.Project, pkg Package, version string) error {
	var entry uuid.UUID
	err := s.db.QueryRow(ctx, `SELECT t.id FROM trash_entries t JOIN package_versions v ON t.data->>'version_id' = v.id::text
		WHERE t.project_id = $1 AND t.kind = $2 AND v.package_id = $3 AND v.version = $4`,
		p.ID, string(papelera.PackageVersion), pkg.ID, version).Scan(&entry)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.Restore(ctx, p, entry)
}

// trashedEntry es la versión de una entrada de la papelera de ese proyecto, con su paquete.
func (s *Service) trashedEntry(ctx context.Context, p store.Project, entry uuid.UUID) (d trashed, pkg Package, version string, err error) {
	var raw []byte
	err = s.db.QueryRow(ctx, `SELECT data FROM trash_entries WHERE id = $1 AND project_id = $2 AND kind = $3`,
		entry, p.ID, string(papelera.PackageVersion)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, pkg, "", papelera.ErrNotFound
	}
	if err != nil {
		return d, pkg, "", err
	}
	if err = json.Unmarshal(raw, &d); err != nil {
		return d, pkg, "", err
	}
	var org uuid.UUID
	var format, name string
	err = s.db.QueryRow(ctx, `SELECT k.org_id, k.format, k.name, v.version FROM package_versions v JOIN packages k ON k.id = v.package_id
		WHERE v.id = $1 AND k.project_id = $2 AND v.retracted_at IS NULL`, d.Version, p.ID).Scan(&org, &format, &name, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, pkg, "", papelera.ErrGone
	}
	if err != nil {
		return d, pkg, "", err
	}
	pkg, err = s.Get(ctx, org, format, name)
	return d, pkg, version, err
}

// Restore devuelve una versión de la papelera. Quién puede lo comprueba quien llama.
func (s *Service) Restore(ctx context.Context, p store.Project, entry uuid.UUID) error {
	d, pkg, _, err := s.trashedEntry(ctx, p, entry)
	if err != nil {
		return err
	}
	defer s.lock(pkg.OrgID, pkg.Format, pkg.Name)()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	res, err := tx.Exec(ctx, `DELETE FROM trash_entries WHERE id = $1`, entry)
	if err != nil {
		return err
	}
	if res.RowsAffected() == 0 {
		return papelera.ErrNotFound
	}
	if _, err := tx.Exec(ctx, `UPDATE package_versions SET trashed_at = NULL WHERE id = $1 AND retracted_at IS NULL`, d.Version); err != nil {
		return err
	}
	if d.LatestTo != uuid.Nil {
		if _, err := tx.Exec(ctx, `UPDATE package_tags SET version_id = $2 WHERE package_id = $1 AND tag = 'latest' AND version_id = $3`,
			pkg.ID, d.Version, d.LatestTo); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE packages SET rev = rev + 1, updated_at = now() WHERE id = $1`, pkg.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Purge elimina para siempre una versión de la papelera; a un agente, papelera.ErrPeople.
func (s *Service) Purge(ctx context.Context, p store.Project, entry uuid.UUID, by authz.Actor) error {
	if !by.IsHuman() {
		return papelera.ErrPeople
	}
	_, pkg, version, err := s.trashedEntry(ctx, p, entry)
	if err != nil {
		return err
	}
	return s.Retract(ctx, p, pkg, version, by)
}
