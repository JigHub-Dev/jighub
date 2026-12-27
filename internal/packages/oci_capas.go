package packages

// Las capas de los contenedores: un archivo por contenido en DataDir/packages/oci y, en la base, qué repositorio lo tiene.
// Las subidas a medias viven en DataDir/packages/tmp, que el barrido vacía a las 24 h.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Lo que una cuenta puede tener a medias a la vez.
const (
	maxOCIPendingBytes int64 = 8 << 30
	maxOCISessions           = 100
)

// OCIRepo es desde dónde se miran las capas de una imagen. Project: el proyecto del paquete, si quien pide puede verlo o
// publicar en él; cero si no hay paquete que ver, y entonces solo cuentan las capas que subió User y aún no usa nadie.
type OCIRepo struct {
	Org     uuid.UUID
	Name    string
	Project uuid.UUID
	User    uuid.UUID
}

func stripe(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() % 64)
}

// Guardar y borrar el archivo de un digest van de uno en uno: borrar el que nadie usa no se cruza con quien lo vuelve a subir.
var ociBlobLocks [64]sync.Mutex

func lockBlob(digest string) func() {
	m := &ociBlobLocks[stripe(digest)]
	m.Lock()
	return m.Unlock
}

func (s *Service) blobPath(digest string) string {
	h := strings.TrimPrefix(digest, "sha256:")
	return filepath.Join(s.dir, "packages", "oci", h[:2], h)
}

// Blob dice el tamaño de una capa que ese repositorio tiene.
func (s *Service) Blob(ctx context.Context, r OCIRepo, digest string) (int64, bool, error) {
	if !ValidDigest(digest) {
		return 0, false, nil
	}
	var size int64
	err := s.db.QueryRow(ctx, `SELECT size FROM package_blobs WHERE project_id = $1 AND name = $2 AND digest = $3
		UNION ALL SELECT size FROM package_pending_blobs WHERE org_id = $4 AND name = $2 AND digest = $3 AND uploader = $5
		LIMIT 1`, r.Project, r.Name, digest, r.Org, r.User).Scan(&size)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return size, err == nil, err
}

// OpenBlob abre el archivo de una capa; quien llama ya comprobó con Blob que la puede leer.
func (s *Service) OpenBlob(digest string) (*os.File, error) { return os.Open(s.blobPath(digest)) }

// Mount da a un repositorio una capa que otro (from, ya comprobado) tiene. false: from no la tiene y hay que subirla.
func (s *Service) Mount(ctx context.Context, from, to OCIRepo, digest string) (bool, error) {
	size, ok, err := s.Blob(ctx, from, digest)
	if err != nil || !ok {
		return false, err
	}
	err = s.keepBlob(ctx, to, digest, size, "")
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// repoBytes es lo que ocupan las capas del repositorio, y si ya tiene esa.
func (s *Service) repoBytes(ctx context.Context, r OCIRepo, digest string) (total int64, has bool, err error) {
	q := `SELECT coalesce(sum(size), 0)::bigint, coalesce(bool_or(digest = $3), false) FROM package_blobs WHERE project_id = $1 AND name = $2`
	args := []any{r.Project, r.Name, digest}
	if r.Project == uuid.Nil {
		q = `SELECT coalesce(sum(size), 0)::bigint, coalesce(bool_or(digest = $3), false) FROM package_pending_blobs WHERE org_id = $1 AND name = $2 AND uploader = $4`
		args = []any{r.Org, r.Name, digest, r.User}
	}
	err = s.db.QueryRow(ctx, q, args...).Scan(&total, &has)
	return total, has, err
}

func tooBigImage() error {
	return tooBig("Las capas de esta imagen pasarían de %s en total. Pide a una persona que mantenga el proyecto que retire versiones viejas, o publica con otro nombre.", human(MaxPackageBytes)) // idioma: no, va al cliente de contenedores
}

// keepBlob apunta una capa en el repositorio y, con tmp, guarda su archivo. Cuenta en el espacio una vez por repositorio.
func (s *Service) keepBlob(ctx context.Context, r OCIRepo, digest string, size int64, tmp string) error {
	total, has, err := s.repoBytes(ctx, r, digest)
	if err != nil {
		return err
	}
	add := size
	if has {
		add = 0
	}
	if total+add > MaxPackageBytes {
		return tooBigImage()
	}
	defer lockBlob(digest)()
	final := s.blobPath(digest)
	created := false
	switch _, err := os.Stat(final); {
	case err == nil: // ese contenido ya está: una sola vez en disco
	case tmp == "":
		return fs.ErrNotExist
	default:
		if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
			return err
		}
		if err := os.Rename(tmp, final); err != nil {
			return err
		}
		created = true
	}
	err = s.Storage.ReserveStorage(ctx, store.New(s.db), r.Org, add, func(ctx context.Context, _ store.Querier) error {
		if r.Project != uuid.Nil {
			_, err := s.db.Exec(ctx, `INSERT INTO package_blobs (project_id, name, digest, size) VALUES ($1, $2, $3, $4)
				ON CONFLICT (project_id, name, digest) DO UPDATE SET touched_at = now()`, r.Project, r.Name, digest, size)
			return err
		}
		_, err := s.db.Exec(ctx, `INSERT INTO package_pending_blobs (org_id, name, digest, size, uploader) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (org_id, name, digest, uploader) DO UPDATE SET touched_at = now()`, r.Org, r.Name, digest, size, r.User)
		return err
	})
	if err != nil && created {
		s.removeUnusedLocked(context.WithoutCancel(ctx), digest)
	}
	return err
}

// removeUnusedLocked borra el archivo de una capa que ningún repositorio tiene. Se llama con el cerrojo del digest.
func (s *Service) removeUnusedLocked(ctx context.Context, digest string) {
	all := rls.Maintenance(ctx, "paquetes: si alguna organización usa todavía una capa") // idioma: no, registro
	var used bool
	err := s.pool.QueryRow(all, `SELECT EXISTS (SELECT 1 FROM package_blobs WHERE digest = $1) OR EXISTS (SELECT 1 FROM package_pending_blobs WHERE digest = $1)`, digest).Scan(&used)
	if err != nil {
		logWarn(ctx, "no se pudo mirar si una capa se usa", err) // idioma: no, registro
		return
	}
	if !used {
		_ = os.Remove(s.blobPath(digest))
	}
}

func (s *Service) removeUnused(ctx context.Context, digest string) {
	defer lockBlob(digest)()
	s.removeUnusedLocked(ctx, digest)
}

// linkBlobs comprueba que las capas de un manifiesto están en el repositorio, pasa las pendientes al proyecto y apunta que
// ese manifiesto las usa. Las filas quedan bloqueadas hasta apuntarlo: quitar otra versión no se las lleva entretanto.
func (s *Service) linkBlobs(ctx context.Context, r OCIRepo, manifest string, blobs []ociDescriptor) error {
	tx, err := db.Begin(ctx, s.pool)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	for _, d := range blobs {
		var size int64
		err := tx.QueryRow(ctx, `SELECT size FROM package_blobs WHERE project_id = $1 AND name = $2 AND digest = $3 FOR UPDATE`, r.Project, r.Name, d.Digest).Scan(&size)
		if errors.Is(err, pgx.ErrNoRows) {
			err = tx.QueryRow(ctx, `DELETE FROM package_pending_blobs WHERE org_id = $1 AND name = $2 AND digest = $3 AND uploader = $4 RETURNING size`,
				r.Org, r.Name, d.Digest, r.User).Scan(&size)
			if errors.Is(err, pgx.ErrNoRows) {
				return ociFail(http.StatusBadRequest, "MANIFEST_BLOB_UNKNOWN", "Falta una capa del manifiesto (%s): vuelve a subir la imagen.", ShortVersion(d.Digest)) // idioma: no, va al cliente de contenedores
			}
			if err == nil {
				_, err = tx.Exec(ctx, `INSERT INTO package_blobs (project_id, name, digest, size) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, r.Project, r.Name, d.Digest, size)
			}
		}
		if err != nil {
			return err
		}
		if size != d.Size {
			return ociFail(http.StatusBadRequest, "SIZE_INVALID", "El manifiesto dice otro tamaño que el de la capa %s.", ShortVersion(d.Digest)) // idioma: no, va al cliente de contenedores
		}
		if _, err := tx.Exec(ctx, `INSERT INTO package_manifest_uses (project_id, name, manifest, digest) VALUES ($1, $2, $3, $4)
			ON CONFLICT (project_id, name, manifest, digest) DO UPDATE SET created_at = now()`, r.Project, r.Name, manifest, d.Digest); err != nil {
			return err
		}
	}
	var total int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(b.size), 0)::bigint FROM package_blobs b WHERE b.project_id = $1 AND b.name = $2
		AND EXISTS (SELECT 1 FROM package_manifest_uses u WHERE u.project_id = b.project_id AND u.name = b.name AND u.digest = b.digest)`,
		r.Project, r.Name).Scan(&total); err != nil {
		return err
	}
	if total > MaxPackageBytes {
		return tooBigImage()
	}
	return tx.Commit(ctx)
}

// forgetUses deshace lo apuntado para un manifiesto que al final no se publicó.
func (s *Service) forgetUses(ctx context.Context, r OCIRepo, manifest string) {
	_, err := s.db.Exec(ctx, `DELETE FROM package_manifest_uses u WHERE u.project_id = $1 AND u.name = $2 AND u.manifest = $3
		AND NOT EXISTS (SELECT 1 FROM packages k JOIN package_versions v ON v.package_id = k.id
			WHERE k.project_id = u.project_id AND k.format = 'oci' AND k.name = u.name AND v.version = u.manifest AND v.retracted_at IS NULL)`,
		r.Project, r.Name, manifest)
	if err != nil {
		logWarn(ctx, "no se pudo deshacer lo de un manifiesto no publicado", err) // idioma: no, registro
	}
}

// ociDropped quita las capas que solo usaba un manifiesto retirado para siempre.
func ociDropped(ctx context.Context, s *Service, p store.Project, pkg Package, version uuid.UUID) {
	freed, err := s.unuse(ctx, p.ID, pkg.Name, version)
	if err != nil {
		logWarn(ctx, "no se pudieron quitar las capas de una versión retirada", err) // idioma: no, registro
		return
	}
	for _, d := range freed {
		s.removeUnused(ctx, d)
	}
}

func (s *Service) unuse(ctx context.Context, project uuid.UUID, name string, version uuid.UUID) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var manifest string
	if err := tx.QueryRow(ctx, `SELECT version FROM package_versions WHERE id = $1`, version).Scan(&manifest); err != nil {
		return nil, err
	}
	// Primero se bloquean; el borrado, en una orden posterior, ve lo que otro manifiesto haya apuntado entretanto.
	rows, err := tx.Query(ctx, `SELECT b.digest FROM package_blobs b JOIN package_manifest_uses u USING (project_id, name, digest)
		WHERE u.project_id = $1 AND u.name = $2 AND u.manifest = $3 ORDER BY b.digest FOR UPDATE OF b`, project, name, manifest)
	if err != nil {
		return nil, err
	}
	mine, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM package_manifest_uses WHERE project_id = $1 AND name = $2 AND manifest = $3`, project, name, manifest); err != nil {
		return nil, err
	}
	rows, err = tx.Query(ctx, `DELETE FROM package_blobs b WHERE b.project_id = $1 AND b.name = $2 AND b.digest = ANY($3)
		AND NOT EXISTS (SELECT 1 FROM package_manifest_uses u WHERE u.project_id = b.project_id AND u.name = b.name AND u.digest = b.digest)
		RETURNING b.digest`, project, name, mine)
	if err != nil {
		return nil, err
	}
	freed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return freed, tx.Commit(ctx)
}

// sweepOCI quita lo que un push dejó sin manifiesto y los archivos que ningún repositorio tiene. Lo llama SweepFiles.
func (s *Service) sweepOCI(ctx context.Context) {
	all := rls.Maintenance(ctx, "barrer las capas de contenedores que ya no son de nadie") // idioma: no, registro
	old := s.now().Add(-orphanAge)
	for _, q := range []string{
		`DELETE FROM package_manifest_uses u WHERE u.created_at < $1 AND NOT EXISTS (SELECT 1 FROM packages k JOIN package_versions v ON v.package_id = k.id
			WHERE k.project_id = u.project_id AND k.format = 'oci' AND k.name = u.name AND v.version = u.manifest AND v.retracted_at IS NULL)`,
		`DELETE FROM package_blobs b WHERE b.touched_at < $1 AND NOT EXISTS (SELECT 1 FROM package_manifest_uses u
			WHERE u.project_id = b.project_id AND u.name = b.name AND u.digest = b.digest)`,
		`DELETE FROM package_pending_blobs WHERE touched_at < $1`,
	} {
		if _, err := s.pool.Exec(all, q, old); err != nil {
			logWarn(ctx, "no se pudieron barrer las capas sin manifiesto", err) // idioma: no, registro
			return
		}
	}
	err := filepath.WalkDir(filepath.Join(s.dir, "packages", "oci"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().Before(old) && ValidDigest("sha256:"+d.Name()) {
			s.removeUnused(ctx, "sha256:"+d.Name())
		}
		return nil
	})
	if err != nil {
		logWarn(ctx, "no se pudo mirar la carpeta de capas", err) // idioma: no, registro
	}
}

// ---------- subidas por trozos ----------

// Una subida a medias es un archivo cuyo nombre lleva de quién es y para qué imagen: otro no la encuentra.
func (s *Service) uploadFile(r OCIRepo, id uuid.UUID) string {
	who := sha256.Sum256([]byte(r.User.String()))
	repo := sha256.Sum256([]byte(r.Org.String() + "/" + r.Name))
	return filepath.Join(s.dir, "packages", "tmp", "oci-"+hex.EncodeToString(who[:8])+"-"+hex.EncodeToString(repo[:8])+"-"+id.String()+".part")
}

// ociBusy son las subidas en las que hay una petición escribiendo o cerrando: de una en una, o se mezclarían.
var ociBusy sync.Map

var errUploadUnknown = &Error{Status: http.StatusNotFound, Code: "BLOB_UPLOAD_UNKNOWN", Msg: "Esa subida no existe o venció: empieza otra."} // idioma: no, va al cliente de contenedores

func (s *Service) claimUpload(r OCIRepo, id uuid.UUID) (path string, done func(), err error) {
	path = s.uploadFile(r, id)
	if _, busy := ociBusy.LoadOrStore(path, true); busy {
		return "", nil, ociFail(http.StatusRequestedRangeNotSatisfiable, "BLOB_UPLOAD_INVALID", "Ya hay una petición escribiendo en esa subida.") // idioma: no, va al cliente de contenedores
	}
	done = func() { ociBusy.Delete(path) }
	if _, err := os.Stat(path); err != nil {
		done()
		return "", nil, errUploadUnknown
	}
	return path, done, nil
}

// NewUpload abre una subida.
func (s *Service) NewUpload(r OCIRepo) (uuid.UUID, error) {
	if authz.DiskFull() {
		return uuid.Nil, authz.ErrDiskFull
	}
	id := uuid.New()
	path := s.uploadFile(r, id)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return uuid.Nil, err
	}
	mine, _, _ := strings.Cut(strings.TrimPrefix(filepath.Base(path), "oci-"), "-")
	open, err := filepath.Glob(filepath.Join(dir, "oci-"+mine+"-*.part"))
	if err != nil {
		return uuid.Nil, err
	}
	var bytes int64
	for _, f := range open {
		if info, err := os.Stat(f); err == nil {
			bytes += info.Size()
		}
	}
	if len(open) >= maxOCISessions || bytes >= maxOCIPendingBytes {
		return uuid.Nil, &Error{Status: http.StatusTooManyRequests, Code: "TOOMANYREQUESTS", Msg: "Tienes demasiadas subidas de capas a medias: termínalas o espera a que venzan (24 horas)."} // idioma: no, va al cliente de contenedores
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return uuid.Nil, err
	}
	return id, f.Close()
}

// UploadSize es cuánto lleva recibido una subida.
func (s *Service) UploadSize(r OCIRepo, id uuid.UUID) (int64, error) {
	info, err := os.Stat(s.uploadFile(r, id))
	if err != nil {
		return 0, errUploadUnknown
	}
	return info.Size(), nil
}

// Append añade body a la subida; start, si es >= 0, es el byte en que dice empezar. Devuelve lo que lleva.
func (s *Service) Append(r OCIRepo, id uuid.UUID, start int64, body io.Reader) (int64, error) {
	path, done, err := s.claimUpload(r, id)
	if err != nil {
		return 0, err
	}
	defer done()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	size := info.Size()
	if start >= 0 && start != size {
		return size, ociFail(http.StatusRequestedRangeNotSatisfiable, "BLOB_UPLOAD_INVALID", "El trozo no empieza donde acaba lo recibido.") // idioma: no, va al cliente de contenedores
	}
	n, err := io.Copy(f, io.LimitReader(body, MaxOCIBlob-size+1))
	size += n
	if size > MaxOCIBlob {
		_ = os.Remove(path)
		return 0, tooBig("La capa pasa de %s.", human(MaxOCIBlob)) // idioma: no, va al cliente de contenedores
	}
	return size, err
}

// Cancel abandona una subida.
func (s *Service) Cancel(r OCIRepo, id uuid.UUID) error {
	path, done, err := s.claimUpload(r, id)
	if err != nil {
		return err
	}
	defer done()
	return os.Remove(path)
}

// Commit cierra una subida: comprueba el sha256 de lo recibido y guarda la capa en el repositorio.
func (s *Service) Commit(ctx context.Context, r OCIRepo, id uuid.UUID, digest string) error {
	if !ValidDigest(digest) {
		return ociFail(http.StatusBadRequest, "DIGEST_INVALID", "Falta el digest de la capa, en sha256.") // idioma: no, va al cliente de contenedores
	}
	path, done, err := s.claimUpload(r, id)
	if err != nil {
		return err
	}
	defer done()
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	h := sha256.New()
	size, err := io.Copy(h, f)
	_ = f.Close()
	if err != nil {
		return err
	}
	if "sha256:"+hex.EncodeToString(h.Sum(nil)) != digest {
		_ = os.Remove(path)
		return ociFail(http.StatusBadRequest, "DIGEST_INVALID", "Lo recibido no tiene ese digest: la capa se dañó por el camino. Vuelve a subirla.") // idioma: no, va al cliente de contenedores
	}
	defer func() { _ = os.Remove(path) }()
	if err := os.Chmod(path, 0o644); err != nil {
		return err
	}
	return s.keepBlob(ctx, r, digest, size, path)
}

// ConfigLabels son las etiquetas (LABEL) de la configuración de una imagen.
func (s *Service) ConfigLabels(ctx context.Context, r OCIRepo, digest string) map[string]string {
	size, ok, err := s.Blob(ctx, r, digest)
	if err != nil || !ok || size > 1<<20 {
		return nil
	}
	raw, err := os.ReadFile(s.blobPath(digest))
	if err != nil {
		return nil
	}
	var doc struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	return doc.Config.Labels
}

// Labels son las anotaciones del manifiesto y las etiquetas de su configuración: con ellas se sabe de qué proyecto es una
// imagen nueva. Las de los manifiestos sin configuración propia (procedencia) se buscan en lo que la cuenta acaba de subir.
func (s *Service) Labels(ctx context.Context, r OCIRepo, m OCIManifest) []map[string]string {
	out := []map[string]string{m.Annotations, s.ConfigLabels(ctx, r, m.config)}
	rows, err := s.db.Query(ctx, `SELECT digest FROM package_pending_blobs WHERE org_id = $1 AND name = $2 AND uploader = $3 AND size <= 65536
		ORDER BY touched_at DESC LIMIT 8`, r.Org, r.Name, r.User)
	if err != nil {
		return out
	}
	pending, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return out
	}
	for _, d := range pending {
		out = append(out, s.ConfigLabels(ctx, r, d))
	}
	return out
}
