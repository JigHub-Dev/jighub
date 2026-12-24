package releases

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Formats son los empaquetados de cada versión.
var Formats = []string{"tar.gz", "zip"}

// AssetName es el nombre de un archivo descargable: «proyecto-etiqueta.tar.gz».
func AssetName(project, tag, format string) string { return project + "-" + tag + "." + format }

func (s *Service) assetDir(projectID, relID uuid.UUID) string {
	return filepath.Join(s.dir, "releases", projectID.String(), relID.String())
}

// StartBuild pide los archivos de la versión y los construye en segundo plano (un solo proceso por versión a la vez). Vuelve en seguida.
func (s *Service) StartBuild(p store.Project, rel Release, mtime time.Time) error {
	ctx := rls.WithOrg(context.Background(), p.OrgID)
	for _, f := range Formats {
		if _, err := s.q.UpsertReleaseAsset(ctx, store.UpsertReleaseAssetParams{ReleaseID: rel.ID, Format: f, Name: AssetName(p.Slug, rel.Tag, f)}); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if s.active[rel.ID] {
		s.mu.Unlock()
		return nil
	}
	s.active[rel.ID] = true
	s.mu.Unlock()
	s.builds.Add(1)
	go func() {
		defer s.builds.Done()
		defer obs.Rescue("releases.archivos")
		defer func() {
			s.mu.Lock()
			delete(s.active, rel.ID)
			s.mu.Unlock()
		}()
		s.slots <- struct{}{} // el plazo de construir empieza cuando hay puesto
		defer func() { <-s.slots }()
		bctx, cancel := context.WithTimeout(rls.WithOrg(context.Background(), p.OrgID), 10*time.Minute)
		defer cancel()
		if err := s.Build(bctx, p, rel, mtime); err != nil {
			slog.Warn("no se pudieron construir los archivos de la versión", "proyecto", p.Slug, "versión", rel.Tag, "error", err)
		}
	}()
	return nil
}

// SetMaxBuilds fija cuántas versiones se empaquetan a la vez (una si no se llama). Se llama antes de usar el servicio.
func (s *Service) SetMaxBuilds(n int) { s.slots = make(chan struct{}, max(n, 1)) }

// Wait espera las construcciones que este proceso tiene en marcha (al apagarse).
func (s *Service) Wait() { s.builds.Wait() }

// Building dice si este proceso está construyendo los archivos de la versión.
func (s *Service) Building(relID uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active[relID]
}

// Resume vuelve a lanzar la construcción de una versión cuyos archivos quedaron «pendientes» sin que este proceso los esté haciendo
// (el servidor se reinició a medias). Devuelve si lanzó algo.
func (s *Service) Resume(p store.Project, rel Release, assets []Asset, mtime time.Time) bool {
	if rel.Draft || s.Building(rel.ID) {
		return false
	}
	for _, a := range assets {
		if a.State == "pending" {
			return s.StartBuild(p, rel, mtime) == nil
		}
	}
	return false
}

// Build exporta el árbol de @tx de la versión y lo empaqueta en todos los formatos. Es determinista: mismas entradas, mismos bytes
// (fecha fija, dueño 0, orden por ruta), así que la suma de una versión no cambia si se reconstruye.
func (s *Service) Build(ctx context.Context, p store.Project, rel Release, mtime time.Time) error {
	assets, err := s.q.ListReleaseAssets(ctx, rel.ID)
	if err != nil {
		return err
	}
	// El árbol se lee del tronco de la versión, y su fecha también: quien llama solo sabe las de principal.
	ctx = jigd.WithTrunk(ctx, rel.Trunk)
	if !rel.OnPrincipal() {
		if mtime, err = s.trunkTime(ctx, p, rel); err != nil {
			return s.failAll(ctx, assets, fmt.Errorf("no pude leer %s en jig: %w", rel.Ref(), err))
		}
	}
	entries, err := s.collect(ctx, p.JigdProject, rel.Tx)
	if err != nil {
		return s.failAll(ctx, assets, fmt.Errorf("no pude leer el árbol de %s en jig: %w", rel.Ref(), err))
	}
	// Antes de escribir nada se aparta lo más que pueden ocupar los que faltan: publicar versión tras versión no llena el disco.
	var missing int64
	for _, a := range assets {
		if a.State != "ready" {
			missing += packedSize(entries)
		}
	}
	if missing == 0 {
		return nil
	}
	if authz.DiskFull() {
		return s.failAll(ctx, assets, fail("El servidor tiene el disco casi lleno: no se generan archivos. Vuelve a pedirlos más tarde."))
	}
	release, err := s.Storage.Reserve(ctx, p.OrgID, missing)
	if err != nil {
		var full *quota.Exceeded
		if errors.As(err, &full) && full.Installation {
			return s.failAll(ctx, assets, fail("El servidor no tiene sitio: no se generan archivos. Vuelve a pedirlos más tarde."))
		}
		if errors.As(err, &full) { // el mensaje lo ve quien ve la versión: no dice cuánto ocupa el dueño
			return s.failAll(ctx, assets, fail("No queda espacio para generar los archivos: libera sitio en Ajustes → Espacio y vuelve a pedirlos."))
		}
		return s.failAll(ctx, assets, fmt.Errorf("no se pudo comprobar el espacio: %w", err))
	}
	defer release()
	if err := os.MkdirAll(s.assetDir(p.ID, rel.ID), 0o755); err != nil {
		return s.failAll(ctx, assets, err)
	}
	prefix := p.Slug + "-" + rel.Tag
	var firstErr error
	for _, a := range assets {
		if a.State == "ready" {
			continue
		}
		key := filepath.Join("releases", p.ID.String(), rel.ID.String(), a.Name)
		size, sum, err := pack(ctx, a.Format, entries, filepath.Join(s.dir, key), prefix, mtime)
		if err != nil {
			_ = os.Remove(filepath.Join(s.dir, key))
			_ = s.q.FailReleaseAsset(ctx, store.FailReleaseAssetParams{ID: a.ID, Error: buildFailed(err)})
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := s.q.FinishReleaseAsset(ctx, store.FinishReleaseAssetParams{ID: a.ID, Size: size, Sha256: sum, StorageKey: key}); err != nil {
			return err
		}
	}
	return firstErr
}

// buildFailed es lo que se guarda y ve cualquiera que vea la versión. Un fallo que no se escribió para la persona puede llevar
// rutas del servidor o lo que dijo jig: eso solo va al registro (StartBuild).
func buildFailed(err error) string {
	if IsUserError(err) {
		return err.Error()
	}
	return "No se pudieron generar los archivos. Vuelve a pedirlos en un momento."
}

func (s *Service) failAll(ctx context.Context, assets []store.ReleaseAsset, err error) error {
	for _, a := range assets {
		if a.State != "ready" {
			_ = s.q.FailReleaseAsset(ctx, store.FailReleaseAssetParams{ID: a.ID, Error: buildFailed(err)})
		}
	}
	return err
}

type entry struct {
	rel   string
	mode  fs.FileMode
	link  string
	isDir bool
	size  int64
	write func(ctx context.Context, w io.Writer) error // escribe el contenido en w, por trozos si jig lo permite
}

// collect lista el árbol de @tx leyéndolo por el protocolo (`tree` y `cat`): no necesita compartir disco con jigd, y se puede
// pedir por red. Sin seguir enlaces simbólicos; ordenado por ruta para que el empaquetado sea reproducible.
func (s *Service) collect(ctx context.Context, project string, tx uint64) ([]entry, error) {
	var out []entry
	var walkDir func(dir string) error
	walkDir = func(dir string) error {
		// Cada archivo es una pregunta a jig: al ritmo común de los trabajos masivos.
		var t jigd.Tree
		err := jigd.Paced(ctx, func() (err error) {
			t, err = s.jig.Tree(ctx, project, tx, dir)
			return err
		})
		if err != nil {
			return err
		}
		for _, e := range t.Entries {
			e := e
			switch e.Kind {
			case "dir":
				out = append(out, entry{rel: e.Path, mode: 0o755, isDir: true})
				if err := walkDir(e.Path); err != nil {
					return err
				}
			case "symlink":
				var info jigd.CatInfo
				err := jigd.Paced(ctx, func() (err error) {
					info, err = s.jig.Cat(ctx, project, tx, e.Path)
					return err
				})
				if err != nil {
					return err
				}
				out = append(out, entry{rel: e.Path, mode: 0o777, link: info.Target})
			default:
				var info jigd.CatInfo
				err := jigd.Paced(ctx, func() (err error) {
					info, err = s.jig.Cat(ctx, project, tx, e.Path)
					return err
				})
				if err != nil {
					return err
				}
				mode := fs.FileMode(0o644)
				if info.Executable {
					mode = 0o755
				}
				path := e.Path
				out = append(out, entry{rel: path, mode: mode, size: e.Size, write: func(ctx context.Context, w io.Writer) error {
					if err := jigd.Turn(ctx); err != nil {
						return err
					}
					if sc, ok := s.jig.(contentStreamer); ok {
						_, err := sc.StreamContent(ctx, project, tx, path, w)
						return err
					}
					r, _, err := s.jig.OpenContent(ctx, project, tx, path)
					if err != nil {
						return err
					}
					defer r.Close()
					_, err = io.Copy(w, r)
					return err
				}})
			}
		}
		return nil
	}
	if err := walkDir(""); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out, nil
}

type hashWriter struct {
	w io.Writer
	h interface {
		io.Writer
		Sum([]byte) []byte
	}
	n int64
}

func (hw *hashWriter) Write(b []byte) (int, error) {
	n, err := hw.w.Write(b)
	_, _ = hw.h.Write(b[:n])
	hw.n += int64(n)
	return n, err
}

// pack escribe el empaquetado en dst y devuelve su tamaño y su SHA-256.
func pack(ctx context.Context, format string, entries []entry, dst, prefix string, mtime time.Time) (int64, string, error) {
	// Con nombre propio: durante una actualización los dos procesos pueden construir el mismo archivo a la vez.
	f, err := os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".part-*")
	if err != nil {
		return 0, "", err
	}
	hw := &hashWriter{w: f, h: sha256.New()}
	switch format {
	case "tar.gz":
		err = packTar(ctx, hw, entries, prefix, mtime, gzip.BestCompression)
	case "zip":
		err = packZip(ctx, hw, entries, prefix, mtime)
	default:
		err = fmt.Errorf("formato desconocido: %s", format)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return 0, "", err
	}
	if err := os.Chmod(f.Name(), 0o644); err != nil {
		return 0, "", err
	}
	if err := os.Rename(f.Name(), dst); err != nil {
		return 0, "", err
	}
	return hw.n, hex.EncodeToString(hw.h.Sum(nil)), nil
}

func packTar(ctx context.Context, w io.Writer, entries []entry, prefix string, mtime time.Time, level int) error {
	gz, _ := gzip.NewWriterLevel(w, level)
	gz.ModTime = time.Time{}
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: prefix + "/", Mode: 0o755, ModTime: mtime, Format: tar.FormatPAX}); err != nil {
		return err
	}
	for _, e := range entries {
		h := &tar.Header{Name: prefix + "/" + e.rel, Mode: int64(e.mode), ModTime: mtime, Format: tar.FormatPAX}
		switch {
		case e.isDir:
			h.Typeflag, h.Name = tar.TypeDir, h.Name+"/"
		case e.link != "":
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
		default:
			h.Typeflag, h.Size = tar.TypeReg, e.size
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			if err := copyEntry(ctx, tw, e); err != nil {
				return err
			}
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func packZip(ctx context.Context, w io.Writer, entries []entry, prefix string, mtime time.Time) error {
	zw := zip.NewWriter(w)
	for _, e := range entries {
		h := &zip.FileHeader{Name: prefix + "/" + e.rel, Method: zip.Deflate, Modified: mtime}
		switch {
		case e.isDir:
			h.Name += "/"
			h.Method = zip.Store
			h.SetMode(fs.ModeDir | e.mode)
		case e.link != "":
			h.Method = zip.Store
			h.SetMode(fs.ModeSymlink | 0o777)
		default:
			h.SetMode(e.mode)
		}
		fw, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		switch {
		case e.isDir:
		case e.link != "":
			if _, err := io.WriteString(fw, e.link); err != nil {
				return err
			}
		default:
			if err := copyEntry(ctx, fw, e); err != nil {
				return err
			}
		}
	}
	return zw.Close()
}

func copyEntry(ctx context.Context, w io.Writer, e entry) error {
	if err := e.write(ctx, w); err != nil {
		return fmt.Errorf("%s: %w", e.rel, err)
	}
	return nil
}

// contentStreamer es lo que añade el cliente real de jigd: entregar un archivo por trozos y sin tope (OpenContent lo tiene). Si el
// Jig no lo tiene, se usa OpenContent.
type contentStreamer interface {
	StreamContent(ctx context.Context, project string, tx uint64, path string, w io.Writer) (int64, error)
}

// OpenAsset abre un archivo listo para descargar. name es el nombre exacto de la fila (nunca una ruta).
func (s *Service) OpenAsset(ctx context.Context, p store.Project, rel Release, name string) (*os.File, Asset, error) {
	if strings.ContainsAny(name, `/\`) || name == "" {
		return nil, Asset{}, ErrNotFound
	}
	a, err := s.q.GetReleaseAsset(ctx, store.GetReleaseAssetParams{ReleaseID: rel.ID, Name: name})
	if err != nil {
		return nil, Asset{}, ErrNotFound
	}
	asset := Asset{ID: a.ID, Format: a.Format, Name: a.Name, State: a.State, Size: a.Size, SHA256: a.Sha256, Error: a.Error, BuiltAt: a.BuiltAt.Time}
	if a.State != "ready" {
		return nil, asset, fail("Ese archivo todavía no está listo.")
	}
	f, err := os.Open(filepath.Join(s.dir, a.StorageKey))
	if err != nil {
		return nil, asset, fail("El archivo no está en el disco de jighub: pide que se vuelva a construir.")
	}
	return f, asset, nil
}

// Rebuild vuelve a construir los archivos fallidos o perdidos de una versión publicada.
func (s *Service) Rebuild(ctx context.Context, p store.Project, rel Release, mtime time.Time) error {
	if rel.Draft {
		return fail("Los archivos se preparan al publicar la versión.")
	}
	assets, err := s.q.ListReleaseAssets(ctx, rel.ID)
	if err != nil {
		return err
	}
	for _, a := range assets {
		if a.State == "failed" || (a.State == "ready" && !fileExists(filepath.Join(s.dir, a.StorageKey))) {
			if _, err := s.q.ResetReleaseAsset(ctx, a.ID); err != nil {
				return err
			}
		}
	}
	return s.StartBuild(p, rel, mtime)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
