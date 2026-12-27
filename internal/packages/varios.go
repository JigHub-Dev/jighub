package packages

// Los formatos con varios archivos por versión (PyPI: el sdist y las ruedas suben de uno en uno). Se añaden archivos a una
// versión vigente; ninguno se sobrescribe.

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/db"
	"jighub/internal/store"
)

// addFile añade el archivo a una versión que ya existe. done false: la versión no existe y hay que publicarla. Se llama con
// el cerrojo del paquete tomado.
func (s *Service) addFile(ctx context.Context, in Publication) (pkg Package, v Version, done bool, err error) {
	pkg, err = s.Get(ctx, in.Project.OrgID, in.Format, in.Name)
	if errors.Is(err, ErrNotFound) {
		return pkg, v, false, nil
	}
	if err != nil {
		return pkg, v, true, err
	}
	if pkg.ProjectID != in.Project.ID {
		return pkg, v, false, nil // nombre de otro proyecto: lo dice la inserción
	}
	vs, err := s.Versions(ctx, pkg.ID)
	if err != nil {
		return pkg, v, true, err
	}
	v, ok := Find(vs, in.Version)
	if !ok {
		return pkg, v, false, nil
	}
	used := conflict("La versión %s de «%s» ya no admite ese archivo: ninguno se sobrescribe, y una versión retirada o en la papelera no admite más. Sube el número.", in.Version, in.Name) // idioma: no, va al cliente de paquetes
	if !v.Retracted.IsZero() || !v.Trashed.IsZero() {
		return pkg, v, true, used
	}
	total := in.File.Size
	for _, o := range vs {
		for _, f := range o.Files {
			total += f.Size
		}
	}
	for _, f := range v.Files {
		if f.Name == in.Filename {
			return pkg, v, true, used
		}
	}
	if len(v.Files) >= maxFiles {
		return pkg, v, true, invalid("Una versión admite hasta %d archivos.", maxFiles) // idioma: no, va al cliente de paquetes
	}
	if total > MaxPackageBytes {
		return pkg, v, true, tooBig("Este paquete llegaría a más de %s.", human(MaxPackageBytes)) // idioma: no, va al cliente de paquetes
	}
	id := uuid.New()
	key := filepath.Join("packages", in.Project.ID.String(), id.String())
	final := filepath.Join(s.dir, key)
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return pkg, v, true, err
	}
	if err := os.Rename(in.File.path, final); err != nil {
		return pkg, v, true, err
	}
	in.File.release()
	err = s.Storage.ReserveStorage(ctx, store.New(s.db), in.Project.OrgID, in.File.Size, func(ctx context.Context, _ store.Querier) error {
		tx, err := db.Begin(ctx, s.pool)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
		if _, err := tx.Exec(ctx, `INSERT INTO package_files (id, version_id, name, size, sha1, sha256, sha512, storage_key) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			id, v.ID, in.Filename, in.File.Size, in.File.SHA1, in.File.SHA256, in.File.SHA512, key); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE packages SET rev = rev + 1, updated_at = now() WHERE id = $1`, pkg.ID); err != nil {
			return err
		}
		return tx.Commit(ctx)
	})
	if err != nil {
		_ = os.Remove(final)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			err = used
		}
		return pkg, v, true, err
	}
	if vs, err = s.Versions(ctx, pkg.ID); err != nil {
		return pkg, v, true, err
	}
	v, _ = Find(vs, in.Version)
	return pkg, v, true, nil
}
