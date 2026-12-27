package packages

// El disco: recibir un archivo sin cargarlo en memoria y barrer lo que ya no es de nadie.

import (
	"context"
	"crypto/sha1" // #nosec G505 -- npm publica el `shasum` SHA-1 de cada archivo; la integridad real va en SHA-512
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/rls"
)

const orphanAge = 24 * time.Hour

// Staged es un archivo recibido y aún sin publicar. Discard se llama siempre (tras publicar no hace nada).
type Staged struct {
	Size                 int64
	SHA1, SHA256, SHA512 string
	path                 string
	release              func()
}

// Open abre el archivo recibido para comprobarlo.
func (f *Staged) Open() (*os.File, error) { return os.Open(f.path) }

// Discard borra lo recibido y suelta el sitio apartado.
func (f *Staged) Discard() {
	if f == nil {
		return
	}
	_ = os.Remove(f.path)
	f.release()
}

// Stage recibe r en un archivo temporal, con las sumas calculadas al vuelo. Antes aparta `hint` bytes (lo que dice traer, sin
// pasar de limit) del espacio del dueño.
func (s *Service) Stage(ctx context.Context, org uuid.UUID, r io.Reader, hint, limit int64) (*Staged, error) {
	if authz.DiskFull() {
		return nil, authz.ErrDiskFull
	}
	if hint <= 0 || hint > limit {
		hint = limit
	}
	release, err := s.Storage.Reserve(ctx, org, hint)
	if err != nil {
		return nil, err
	}
	out := &Staged{release: release}
	dir := filepath.Join(s.dir, "packages", "tmp")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		release()
		return nil, err
	}
	f, err := os.CreateTemp(dir, "subida-*.part")
	if err != nil {
		release()
		return nil, err
	}
	out.path = f.Name()
	h1, h256, h512 := sha1.New(), sha256.New(), sha512.New() // #nosec G401
	n, err := io.Copy(io.MultiWriter(f, h1, h256, h512), io.LimitReader(r, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		out.Discard()
		return nil, err
	case n > limit:
		out.Discard()
		return nil, tooBig("El archivo pasa el tope de %s. %s", human(limit), shrinkAny) // idioma: no (va al cliente de paquetes)
	}
	out.Size = n
	out.SHA1, out.SHA256 = hex.EncodeToString(h1.Sum(nil)), hex.EncodeToString(h256.Sum(nil))
	out.SHA512 = base64.StdEncoding.EncodeToString(h512.Sum(nil))
	return out, nil
}

// RemoveProjectFiles borra del disco los paquetes de un proyecto ya borrado.
func (s *Service) RemoveProjectFiles(id uuid.UUID) {
	if s.dir == "" || id == uuid.Nil {
		return
	}
	if err := os.RemoveAll(filepath.Join(s.dir, "packages", id.String())); err != nil {
		slog.Warn("paquetes: no se pudieron borrar los archivos de un proyecto borrado", "proyecto", id, "error", err)
	}
}

// SweepFiles borra lo que no es de nadie: carpetas de proyectos que ya no existen, archivos sin fila (un proceso cortado) y
// temporales. Nunca sale de DataDir/packages ni sigue enlaces.
func (s *Service) SweepFiles(ctx context.Context) {
	if s.dir == "" {
		return
	}
	root := filepath.Join(s.dir, "packages")
	dirs, err := os.ReadDir(root)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logWarn(ctx, "no se pudo mirar la carpeta de archivos", err) // idioma: no (registro y rls)
		}
		return
	}
	all := rls.Maintenance(ctx, "barrer los archivos de paquetes que ya no son de nadie") // idioma: no (registro y rls)
	// Ningún proyecto en la base: puede ser la base equivocada. No se borra nada.
	var projects int
	if err := s.db.QueryRow(all, `SELECT count(*) FROM projects`).Scan(&projects); err != nil || projects == 0 {
		return
	}
	old := s.now().Add(-orphanAge)
	defer s.sweepOCI(ctx)
	for _, d := range dirs {
		if !d.IsDir() || d.Name() == "oci" { // las capas tienen su barrido (sweepOCI)
			continue
		}
		dir := filepath.Join(root, d.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			info, err := f.Info()
			if err != nil || !f.Type().IsRegular() || !info.ModTime().Before(old) {
				continue
			}
			if d.Name() != "tmp" {
				var used bool
				key := filepath.Join("packages", d.Name(), f.Name())
				if err := s.db.QueryRow(all, `SELECT EXISTS (SELECT 1 FROM package_files WHERE storage_key = $1)`, key).Scan(&used); err != nil || used {
					continue
				}
			}
			_ = os.Remove(filepath.Join(dir, f.Name()))
		}
		if d.Name() != "tmp" {
			_ = os.Remove(dir) // solo si quedó vacía
		}
	}
}

func logWarn(ctx context.Context, what string, err error) {
	slog.WarnContext(ctx, "paquetes: "+what, "error", err)
}
