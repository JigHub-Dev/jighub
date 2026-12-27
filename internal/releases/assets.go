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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Formats son los empaquetados de cada versión.
var Formats = []string{"tar.gz", "zip"}

// AssetName es el nombre de un archivo descargable: «proyecto-etiqueta.tar.gz».
func AssetName(project, tag, format string) string { return project + "-" + tag + "." + format }

func (s *Service) assetDir(projectID, relID uuid.UUID) string {
	return filepath.Join(s.dir, "releases", projectID.String(), relID.String())
}

func assetKey(projectID, relID uuid.UUID, name string) string {
	return filepath.Join("releases", projectID.String(), relID.String(), name)
}

// StartBuild pide los archivos de la versión y los construye en segundo plano (un solo proceso por versión a la vez). Vuelve en seguida.
func (s *Service) StartBuild(p store.Project, rel Release, mtime time.Time) error {
	return s.StartBuildInLine(p, rel, mtime, nil)
}

// StartBuildInLine es StartBuild para un lote (una migración): las de una misma fila (line) se construyen de una en una, así
// el lote no acapara los puestos. Sin fila, line es nil.
func (s *Service) StartBuildInLine(p store.Project, rel Release, mtime time.Time, line *sync.Mutex) error {
	ctx := rls.WithOrg(context.Background(), p.OrgID)
	for _, f := range Formats {
		if _, err := s.q.UpsertReleaseAsset(ctx, store.UpsertReleaseAssetParams{ReleaseID: rel.ID, Format: f, Name: AssetName(p.Slug, rel.Tag, f)}); err != nil {
			slog.Error("no se pudieron pedir los archivos de la versión", "proyecto", p.Slug, "versión", rel.Tag, "error", err)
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
		if line != nil {
			line.Lock()
			defer line.Unlock()
		}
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

// Mtime es la fecha fija de los archivos de una versión: cuando entró su @tx.
func (s *Service) Mtime(ctx context.Context, projectID uuid.UUID, tx uint64) time.Time {
	if rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: projectID, Tx: int64(tx)}); err == nil && rec.LandedAt.Valid {
		return rec.LandedAt.Time.UTC().Truncate(time.Second)
	}
	return time.Unix(0, 0).UTC()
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
			return s.failAll(ctx, assets, fmt.Errorf("no pude leer %s en jig: %w", rel.Ref(), err)) // idioma: no (registro)
		}
	}
	entries, err := s.collect(ctx, p.JigdProject, rel.Tx)
	if err != nil {
		return s.failAll(ctx, assets, fmt.Errorf("no pude leer el árbol de %s en jig: %w", rel.Ref(), err)) // idioma: no (registro)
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
		return s.failAll(ctx, assets, failEntregaATexto(textos.EntregaADiscoCasiLleno))
	}
	release, err := s.Storage.Reserve(ctx, p.OrgID, missing)
	if err != nil {
		var full *quota.Exceeded
		if errors.As(err, &full) && full.Installation {
			return s.failAll(ctx, assets, failEntregaATexto(textos.EntregaASinSitio))
		}
		if errors.As(err, &full) { // el mensaje lo ve quien ve la versión: no dice cuánto ocupa el dueño
			return s.failAll(ctx, assets, failEntregaATexto(textos.EntregaASinEspacioArch))
		}
		return s.failAll(ctx, assets, fmt.Errorf("no se pudo comprobar el espacio: %w", err)) // idioma: no (registro)
	}
	defer release()
	if err := os.MkdirAll(s.assetDir(p.ID, rel.ID), 0o755); err != nil {
		return s.failAll(ctx, assets, err)
	}
	var todo []store.ReleaseAsset
	var outs []*output
	for _, a := range assets {
		if a.State != "ready" {
			todo = append(todo, a)
			outs = append(outs, newOutput(a.Format, filepath.Join(s.dir, assetKey(p.ID, rel.ID, a.Name)), p.Slug+"-"+rel.Tag, mtime))
		}
	}
	s.pack(ctx, p.JigdProject, rel.Tx, entries, outs)
	var firstErr error
	for i, a := range todo {
		o, key := outs[i], assetKey(p.ID, rel.ID, a.Name)
		if o.err != nil {
			_ = os.Remove(filepath.Join(s.dir, key))
			_ = s.q.FailReleaseAsset(ctx, store.FailReleaseAssetParams{ID: a.ID, Error: buildFailed(o.err)})
			if firstErr == nil {
				firstErr = o.err
			}
			continue
		}
		if err := s.q.FinishReleaseAsset(ctx, store.FinishReleaseAssetParams{ID: a.ID, Size: o.sum.n, Sha256: hex.EncodeToString(o.sum.h.Sum(nil)), StorageKey: key}); err != nil {
			return err
		}
	}
	return firstErr
}

// failEntregaATexto y failEntregaA son fail con la frase en los dos idiomas; Error() sigue en español.
func failEntregaATexto(t idioma.Texto) error {
	return textos.EntregaAConTexto(fail("%s", t.En(idioma.ES)), t)
}

func failEntregaA(f textos.EntregaAFrase) error {
	return textos.EntregaAConFrase(fail("%s", f.ES()), f)
}

// buildFailed es lo que se guarda y ve cualquiera que vea la versión. Un fallo que no se escribió para la persona puede llevar
// rutas del servidor o lo que dijo jig: eso solo va al registro (StartBuild).
func buildFailed(err error) string {
	if IsUserError(err) {
		return err.Error()
	}
	return textos.EntregaANoSeGeneraron.En(idioma.ES) // se guarda y lo da la API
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
	rel     string
	mode    fs.FileMode
	isDir   bool
	symlink bool
	link    string // el destino de un enlace: llega con su contenido, al empaquetar
	size    int64
	hash    string // la huella de su contenido, con la que se pide a jig
}

// batched dice si su contenido se pide junto con el de otros; uno grande se lee por trozos.
func (e entry) batched() bool { return e.symlink || !e.isDir && e.size <= jigd.BlobsBytesPerCall }

// collect lista el árbol de @tx leyéndolo por el protocolo (`tree`, una pregunta por carpeta): no necesita compartir disco con
// jigd. Sin seguir enlaces simbólicos; ordenado por ruta para que el empaquetado sea reproducible.
func (s *Service) collect(ctx context.Context, project string, tx uint64) ([]entry, error) {
	var out []entry
	var walkDir func(dir string) error
	walkDir = func(dir string) error {
		var t jigd.Tree
		err := jigd.Paced(ctx, func() (err error) { // al ritmo común de los trabajos masivos
			t, err = s.jig.Tree(ctx, project, tx, dir)
			return err
		})
		if err != nil {
			return err
		}
		for _, e := range t.Entries {
			if e.Kind == "dir" {
				out = append(out, entry{rel: e.Path, mode: 0o755, isDir: true})
				if err := walkDir(e.Path); err != nil {
					return err
				}
				continue
			}
			if e.Hash == nil {
				return fmt.Errorf("%s: jig no dio la huella de su contenido", e.Path) // idioma: no (registro)
			}
			it := entry{rel: e.Path, mode: 0o644, size: e.Size, hash: *e.Hash, symlink: e.Kind == "symlink"}
			if it.symlink {
				it.mode = 0o777
			} else {
				m, err := strconv.ParseUint(e.Mode, 8, 32)
				if err != nil {
					return fmt.Errorf("%s: jig no dio sus permisos", e.Path) // idioma: no (registro)
				}
				if m&0o111 != 0 {
					it.mode = 0o755
				}
			}
			out = append(out, it)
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

// archiver es un empaquetado al que se le van añadiendo entradas.
type archiver interface {
	// add escribe la cabecera de e y devuelve dónde va su contenido (nil si no lleva: una carpeta o un enlace).
	add(e entry) (io.Writer, error)
	Close() error
}

// output es uno de los empaquetados que se escriben a la vez. Con err ya no se le escribe más, y los otros siguen.
type output struct {
	dst  string
	file *os.File
	sum  *hashWriter
	arc  archiver
	body io.Writer // donde va el contenido de la entrada en curso
	err  error
}

func newOutput(format, dst, prefix string, mtime time.Time) *output {
	o := &output{dst: dst}
	// Con nombre propio: durante una actualización los dos procesos pueden construir el mismo archivo a la vez.
	if o.file, o.err = os.CreateTemp(filepath.Dir(dst), filepath.Base(dst)+".part-*"); o.err != nil {
		return o
	}
	o.sum = &hashWriter{w: o.file, h: sha256.New()}
	switch format {
	case "tar.gz":
		o.arc, o.err = newTarArchive(o.sum, prefix, mtime)
	case "zip":
		o.arc = &zipArchive{zw: zip.NewWriter(o.sum), prefix: prefix, mtime: mtime}
	default:
		o.err = fmt.Errorf("formato desconocido: %s", format)
	}
	return o
}

// finish cierra el empaquetado y lo deja en su sitio; si algo falló, no deja nada.
func (o *output) finish() {
	if o.file == nil {
		return
	}
	if o.err == nil {
		o.err = o.arc.Close()
	}
	if err := o.file.Close(); o.err == nil {
		o.err = err
	}
	if o.err == nil {
		o.err = os.Chmod(o.file.Name(), 0o644)
	}
	if o.err == nil {
		o.err = os.Rename(o.file.Name(), o.dst)
	}
	if o.err != nil {
		_ = os.Remove(o.file.Name())
	}
}

// outputs reparte lo mismo a todos los empaquetados. Uno que falla (su disco, su formato) no estropea a los demás: Write solo
// falla cuando ya no queda ninguno.
type outputs []*output

func (all outputs) failed() error {
	var first error
	for _, o := range all {
		if o.err == nil {
			return nil
		}
		if first == nil {
			first = o.err
		}
	}
	return first
}

func (all outputs) Write(b []byte) (int, error) {
	for _, o := range all {
		if o.err == nil && o.body != nil {
			_, o.err = o.body.Write(b)
		}
	}
	if err := all.failed(); err != nil {
		return 0, err
	}
	return len(b), nil
}

func (all outputs) add(e entry) error {
	for _, o := range all {
		if o.err == nil {
			if o.body, o.err = o.arc.add(e); o.err != nil {
				o.err = fmt.Errorf("%s: %w", e.rel, o.err)
			}
		}
	}
	return all.failed()
}

// pack escribe todos los empaquetados en una sola pasada: cada contenido se lee de jig una vez. Lo que falle queda en el err de
// cada uno; si lo que falla es leer, en el de todos.
func (s *Service) pack(ctx context.Context, project string, tx uint64, entries []entry, outs outputs) {
	err := s.packEntries(ctx, project, tx, entries, outs)
	for _, o := range outs {
		if o.err == nil {
			o.err = err
		}
		o.finish()
	}
}

func (s *Service) packEntries(ctx context.Context, project string, tx uint64, entries []entry, outs outputs) error {
	if err := outs.failed(); err != nil {
		return err
	}
	var hashes []string
	var sizes []int64
	for _, e := range entries {
		if e.batched() {
			hashes, sizes = append(hashes, e.hash), append(sizes, e.size)
		}
	}
	var blobs map[string][]byte
	left := 0 // entradas que faltan por usar de blobs
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		var data []byte
		if e.batched() {
			if left == 0 {
				blobs = nil // la tanda anterior se suelta antes de traer otra
				left = jigd.Tanda(len(hashes), func(i int) int64 { return sizes[i] })
				var err error
				if blobs, err = s.jig.Blobs(ctx, project, tx, hashes[:left]); err != nil {
					return fmt.Errorf("%s: %w", e.rel, err)
				}
				hashes, sizes = hashes[left:], sizes[left:]
			}
			left--
			var ok bool
			if data, ok = blobs[e.hash]; !ok {
				return fmt.Errorf("%s: jig no dio su contenido", e.rel) // idioma: no (registro)
			}
			if e.symlink {
				if e.link = string(data); e.link == "" {
					return fmt.Errorf("%s: jig no dio el destino del enlace", e.rel) // idioma: no (registro)
				}
			} else if int64(len(data)) != e.size {
				return fmt.Errorf("%s: jig dio %d bytes y son %d", e.rel, len(data), e.size) // idioma: no (registro)
			}
		}
		if err := outs.add(e); err != nil {
			return err
		}
		switch {
		case e.isDir, e.symlink:
		case e.batched():
			if _, err := outs.Write(data); err != nil {
				return fmt.Errorf("%s: %w", e.rel, err)
			}
		default:
			if err := jigd.Turn(ctx); err != nil {
				return err
			}
			if n, err := s.jig.StreamContent(ctx, project, tx, e.rel, outs); err != nil {
				return fmt.Errorf("%s: %w", e.rel, err)
			} else if n != e.size {
				return fmt.Errorf("%s: jig dio %d bytes y son %d", e.rel, n, e.size) // idioma: no (registro)
			}
		}
	}
	return nil
}

type tarArchive struct {
	gz     *gzip.Writer
	tw     *tar.Writer
	prefix string
	mtime  time.Time
}

func newTarArchive(w io.Writer, prefix string, mtime time.Time) (*tarArchive, error) {
	gz, _ := gzip.NewWriterLevel(w, gzip.BestCompression)
	gz.ModTime = time.Time{}
	a := &tarArchive{gz: gz, tw: tar.NewWriter(gz), prefix: prefix, mtime: mtime}
	return a, a.tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: prefix + "/", Mode: 0o755, ModTime: mtime, Format: tar.FormatPAX})
}

func (a *tarArchive) add(e entry) (io.Writer, error) {
	h := &tar.Header{Name: a.prefix + "/" + e.rel, Mode: int64(e.mode), ModTime: a.mtime, Format: tar.FormatPAX}
	switch {
	case e.isDir:
		h.Typeflag, h.Name = tar.TypeDir, h.Name+"/"
	case e.symlink:
		h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
	default:
		h.Typeflag, h.Size = tar.TypeReg, e.size
	}
	if err := a.tw.WriteHeader(h); err != nil || h.Typeflag != tar.TypeReg {
		return nil, err
	}
	return a.tw, nil
}

func (a *tarArchive) Close() error {
	if err := a.tw.Close(); err != nil {
		return err
	}
	return a.gz.Close()
}

type zipArchive struct {
	zw     *zip.Writer
	prefix string
	mtime  time.Time
}

func (a *zipArchive) add(e entry) (io.Writer, error) {
	h := &zip.FileHeader{Name: a.prefix + "/" + e.rel, Method: zip.Deflate, Modified: a.mtime}
	switch {
	case e.isDir:
		h.Name += "/"
		h.Method = zip.Store
		h.SetMode(fs.ModeDir | e.mode)
	case e.symlink:
		h.Method = zip.Store
		h.SetMode(fs.ModeSymlink | 0o777)
	default:
		h.SetMode(e.mode)
	}
	w, err := a.zw.CreateHeader(h)
	if err != nil || e.isDir {
		return nil, err
	}
	if e.symlink {
		_, err := io.WriteString(w, e.link)
		return nil, err
	}
	return w, nil
}

func (a *zipArchive) Close() error { return a.zw.Close() }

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
		return nil, asset, failEntregaATexto(textos.EntregaAArchivoNoListo)
	}
	f, err := os.Open(filepath.Join(s.dir, a.StorageKey))
	if err != nil {
		return nil, asset, failEntregaATexto(textos.EntregaAArchivoNoEnDisco)
	}
	return f, asset, nil
}

// Rebuild vuelve a construir los archivos fallidos o perdidos de una versión publicada.
func (s *Service) Rebuild(ctx context.Context, p store.Project, rel Release, mtime time.Time) error {
	if rel.Draft {
		return failEntregaATexto(textos.EntregaAAlPublicar)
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
