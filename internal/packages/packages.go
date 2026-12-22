// Package packages son los paquetes de jighub: un proyecto publica versiones y otros las instalan con su herramienta de
// siempre (docs/diseno/paquetes.md). Hoy hay dos formatos, npm y archivos genéricos; uno nuevo (contenedores, Cargo…) se
// añade en `formats` y con su protocolo de red en internal/web. Lo demás (versiones que no se sobrescriben, lápidas,
// etiquetas, espacio, topes) es común.
//
// El paquete no decide permisos: quien llama pregunta a authz sobre el proyecto del paquete.
package packages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Formatos admitidos.
const (
	NPM     = "npm"
	Generic = "generic"
)

// Topes. Se cambian aquí.
const (
	MaxNPMFile       int64 = 100 << 20 // el .tgz
	MaxUnpacked      int64 = 500 << 20 // el .tgz descomprimido
	MaxTarEntries          = 10_000
	MaxGenericFile   int64 = 256 << 20
	MaxPackageBytes  int64 = 2 << 30 // archivos de todas las versiones de un paquete
	MaxVersions            = 1000    // por paquete, contando las retiradas
	MaxPerProject          = 100     // paquetes por proyecto
	MaxManifest            = 256 << 10
	MaxManifestTotal int64 = 8 << 20 // manifiestos de un paquete: el índice de npm los lleva todos
	MaxReadme              = 256 << 10
	MaxTags                = 20
)

type format struct {
	validName    func(string) bool
	validVersion func(string) bool
	maxFile      int64
}

var formats = map[string]format{
	NPM:     {validName: validName, validVersion: validNPMVersion, maxFile: MaxNPMFile},
	Generic: {validName: validName, validVersion: validGenericVersion, maxFile: MaxGenericFile},
}

// MaxFile es el tope de un archivo de ese formato (0 si el formato no existe).
func MaxFile(f string) int64 { return formats[f].maxFile }

// ValidName dice si es un nombre de paquete de ese formato (sin la organización).
func ValidName(f, name string) bool { sp, ok := formats[f]; return ok && sp.validName(name) }

// ValidVersion dice si es un número de versión de ese formato.
func ValidVersion(f, v string) bool { sp, ok := formats[f]; return ok && sp.validVersion(v) }

// Error es un fallo con un texto para la persona y el estado HTTP que le toca.
type Error struct {
	Status int
	Code   string
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func fail(status int, code, msg string, a ...any) error {
	return &Error{Status: status, Code: code, Msg: fmt.Sprintf(msg, a...)}
}

func invalid(msg string, a ...any) error {
	return fail(http.StatusUnprocessableEntity, "invalid", msg, a...)
}

func tooBig(msg string, a ...any) error {
	return fail(http.StatusRequestEntityTooLarge, "too_large", msg, a...)
}

func conflict(msg string, a ...any) error { return fail(http.StatusConflict, "conflict", msg, a...) }

// ErrNotFound dice que no existe (quien no puede verlo recibe lo mismo).
var ErrNotFound = &Error{Status: http.StatusNotFound, Code: "not_found", Msg: "No existe ese paquete."}

// ErrTaken dice que el nombre no se puede usar. No dice de quién es: puede ser de un proyecto privado.
var ErrTaken = &Error{Status: http.StatusConflict, Code: "name_taken", Msg: "Ese nombre no está disponible en esta organización."}

// ErrStale dice que el paquete cambió desde que se leyó.
var ErrStale = &Error{Status: http.StatusConflict, Code: "conflict", Msg: "El paquete cambió entretanto: vuelve a intentarlo."}

// Storage aplica el tope de espacio del dueño (*espacio.Service, como en releases).
type Storage interface {
	ReserveStorage(ctx context.Context, q store.Querier, org uuid.UUID, add int64, insert func(context.Context, store.Querier) error) error
	Reserve(ctx context.Context, org uuid.UUID, bytes int64) (release func(), err error)
}

type unlimited struct{}

func (unlimited) ReserveStorage(ctx context.Context, q store.Querier, _ uuid.UUID, _ int64, insert func(context.Context, store.Querier) error) error {
	return insert(ctx, q)
}

func (unlimited) Reserve(context.Context, uuid.UUID, int64) (func(), error) { return func() {}, nil }

// Package es un paquete.
type Package struct {
	ID, ProjectID, OrgID uuid.UUID
	Format, Name         string
	Keep                 int // 0: no se retira nada solo
	Rev                  int64
	Created, Updated     time.Time
	// Solo en las listas: la última versión y la suma de descargas.
	Latest    string
	Downloads int64
}

// File es el archivo de una versión.
type File struct {
	ID                   uuid.UUID
	Name                 string
	Size                 int64
	SHA1, SHA256, SHA512 string // sha1 y sha256 en hexadecimal; sha512 en base64 (el `integrity` de npm)
	key                  string
}

// Version es una versión de un paquete; retirada, es una lápida sin archivo ni manifiesto.
type Version struct {
	ID          uuid.UUID
	Version     string
	Tx          uint64
	TxDeclared  bool
	Manifest    json.RawMessage
	PublishedBy string
	Published   time.Time
	Retracted   time.Time // cero: vigente
	RetractedBy string
	Downloads   int64
	File        *File
	Tags        []string
}

// Service es el servicio de paquetes.
type Service struct {
	pool *pgxpool.Pool
	db   db.Joined // dentro de una transacción (el cerrojo del espacio) va por su conexión
	dir  string
	now  func() time.Time

	locks [64]sync.Mutex

	Storage Storage
	// OnPublish y OnRetract avisan (webhooks, auditoría). Nil no hace nada.
	OnPublish func(ctx context.Context, p store.Project, pkg Package, v Version)
	OnRetract func(ctx context.Context, p store.Project, pkg Package, version, by string)
}

// New crea el servicio. dir es la carpeta de datos de jighub.
func New(pool *pgxpool.Pool, dir string) *Service {
	return &Service{pool: pool, db: db.Joined{Pool: pool}, dir: dir, now: time.Now, Storage: unlimited{}}
}

// lock deja de una en una las operaciones sobre un paquete.
func (s *Service) lock(org uuid.UUID, f, name string) func() {
	h := fnv.New32a()
	_, _ = h.Write(org[:])
	_, _ = h.Write([]byte(f + "/" + name))
	m := &s.locks[h.Sum32()%uint32(len(s.locks))]
	m.Lock()
	return m.Unlock
}

// Sin el README: es contenido y se pide aparte (Readme).
const pkgColumns = `id, project_id, org_id, format, name, coalesce(keep_versions, 0), rev, created_at, updated_at`

func scanPackage(row pgx.Row) (Package, error) {
	var p Package
	err := row.Scan(&p.ID, &p.ProjectID, &p.OrgID, &p.Format, &p.Name, &p.Keep, &p.Rev, &p.Created, &p.Updated)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// ErrSuspended es la respuesta a quien podía leer o publicar en un proyecto que la instalación cerró.
var ErrSuspended = &Error{Status: http.StatusForbidden, Code: "suspended", Msg: "La administración de la instalación cerró este proyecto: sus paquetes no se sirven ni se aceptan."}

// Suspended dice si la instalación cerró el proyecto: ocultado por moderación, o de lo que escondió la suspensión de una
// cuenta. Entonces no se sirve ni se publica nada, ni a sus miembros: un paquete es código que otros ejecutan.
func (s *Service) Suspended(ctx context.Context, p store.Project) (bool, error) {
	var out bool
	err := s.db.QueryRow(rls.Maintenance(ctx, "paquetes: si la instalación cerró el proyecto"), `
		SELECT EXISTS (SELECT 1 FROM moderation_actions WHERE project_id = $1 AND undone_at IS NULL)
		    OR EXISTS (SELECT 1 FROM account_suspensions WHERE hidden->'projects' ? $2 OR hidden->'closed' ? $3)`,
		p.ID, p.ID.String(), p.OrgID.String()).Scan(&out)
	return out, err
}

// Get lee un paquete de una organización.
func (s *Service) Get(ctx context.Context, org uuid.UUID, f, name string) (Package, error) {
	return scanPackage(s.db.QueryRow(ctx, `SELECT `+pkgColumns+` FROM packages WHERE org_id = $1 AND format = $2 AND name = $3`, org, f, name))
}

// Readme es el README del paquete: solo para quien lo va a enseñar.
func (s *Service) Readme(ctx context.Context, pkg uuid.UUID) (string, error) {
	var out string
	err := s.db.QueryRow(ctx, `SELECT readme FROM packages WHERE id = $1`, pkg).Scan(&out)
	return out, err
}

// PackumentSize es, por lo alto, lo que ocupará el índice de npm del paquete: manifiestos, lo de cada versión y el README.
func (s *Service) PackumentSize(ctx context.Context, pkg uuid.UUID) (int64, error) {
	var out int64
	// El README puede crecer seis veces al escaparse.
	err := s.db.QueryRow(ctx, `SELECT coalesce((SELECT sum(octet_length(manifest::text) + 1024) FROM package_versions WHERE package_id = $1), 0)::bigint
		+ 6 * coalesce((SELECT octet_length(readme) FROM packages WHERE id = $1), 0)::bigint`, pkg).Scan(&out)
	return out, err
}

// List son los paquetes de una organización (project uuid.Nil: todos; quien llama filtra por permisos), sin README.
func (s *Service) List(ctx context.Context, org, project uuid.UUID) ([]Package, error) {
	rows, err := s.db.Query(ctx, `
		SELECT p.id, p.project_id, p.org_id, p.format, p.name, coalesce(p.keep_versions, 0), p.rev, p.created_at, p.updated_at,
		       coalesce((SELECT v.version FROM package_tags t JOIN package_versions v ON v.id = t.version_id WHERE t.package_id = p.id AND t.tag = 'latest'),
		                (SELECT v.version FROM package_versions v WHERE v.package_id = p.id AND v.retracted_at IS NULL ORDER BY v.published_at DESC LIMIT 1), ''),
		       coalesce((SELECT sum(v.downloads) FROM package_versions v WHERE v.package_id = p.id), 0)::bigint
		FROM packages p WHERE p.org_id = $1 AND ($2::uuid IS NULL OR p.project_id = $2)
		ORDER BY p.name, p.format LIMIT 2000`, org, nilIfZero(project))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Package{}
	for rows.Next() {
		var p Package
		if err := rows.Scan(&p.ID, &p.ProjectID, &p.OrgID, &p.Format, &p.Name, &p.Keep, &p.Rev, &p.Created, &p.Updated, &p.Latest, &p.Downloads); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func nilIfZero(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

// Versions son las versiones del paquete, la última publicada primero, con sus etiquetas y su archivo. No lee los manifiestos.
func (s *Service) Versions(ctx context.Context, pkg uuid.UUID) ([]Version, error) {
	return s.versions(ctx, pkg, false)
}

// VersionsWithManifest es Versions con los manifiestos: solo para el índice de npm, que los lleva todos. Llegan sin las claves
// que pone el índice (name, version, _id, dist, jighub), para añadirlas sin descodificar el resto.
func (s *Service) VersionsWithManifest(ctx context.Context, pkg uuid.UUID) ([]Version, error) {
	return s.versions(ctx, pkg, true)
}

func (s *Service) versions(ctx context.Context, pkg uuid.UUID, manifests bool) ([]Version, error) {
	rows, err := s.db.Query(ctx, `
		SELECT v.id, v.version, v.tx, v.tx_declared, CASE WHEN $2 THEN v.manifest - '{name,version,_id,dist,jighub}'::text[] END, v.published_by, v.published_at, v.retracted_at, v.retracted_by, v.downloads,
		       f.id, f.name, f.size, f.sha1, f.sha256, f.sha512, f.storage_key,
		       coalesce((SELECT array_agg(t.tag ORDER BY t.tag) FROM package_tags t WHERE t.version_id = v.id), '{}')
		FROM package_versions v LEFT JOIN package_files f ON f.version_id = v.id
		WHERE v.package_id = $1 ORDER BY v.published_at DESC, v.version DESC`, pkg, manifests)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		var v Version
		var tx int64
		var retracted *time.Time
		var fid *uuid.UUID
		var name, sha1, sha256, sha512, key *string
		var size *int64
		if err := rows.Scan(&v.ID, &v.Version, &tx, &v.TxDeclared, &v.Manifest, &v.PublishedBy, &v.Published, &retracted, &v.RetractedBy, &v.Downloads,
			&fid, &name, &size, &sha1, &sha256, &sha512, &key, &v.Tags); err != nil {
			return nil, err
		}
		v.Tx = uint64(tx)
		if retracted != nil {
			v.Retracted = *retracted
		}
		if fid != nil {
			v.File = &File{ID: *fid, Name: *name, Size: *size, SHA1: *sha1, SHA256: *sha256, SHA512: *sha512, key: *key}
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Find busca una versión en la lista.
func Find(vs []Version, version string) (Version, bool) {
	for _, v := range vs {
		if v.Version == version {
			return v, true
		}
	}
	return Version{}, false
}

// Open abre el archivo de una versión vigente.
func (s *Service) Open(v Version) (*os.File, error) {
	if v.File == nil || !v.Retracted.IsZero() {
		return nil, ErrNotFound
	}
	f, err := os.Open(filepath.Join(s.dir, v.File.key))
	if err != nil {
		return nil, invalid("El archivo no está en el disco de jighub.")
	}
	return f, nil
}

// CountDownload suma una descarga completa. Solo cuenta; no guarda quién.
func (s *Service) CountDownload(ctx context.Context, version uuid.UUID) {
	_, _ = s.db.Exec(ctx, `UPDATE package_versions SET downloads = downloads + 1 WHERE id = $1`, version)
}

// Publication es lo que se publica. El archivo ya está recibido (Stage) y comprobado.
type Publication struct {
	Project    store.Project
	Format     string
	Name       string
	Version    string
	Filename   string
	Tx         uint64
	TxDeclared bool
	Manifest   json.RawMessage
	Readme     string
	Tags       []string // vacío en npm: latest; en genéricos siempre latest
	By         string
	ByID       uuid.UUID
	File       *Staged
}

// Publish guarda una versión nueva. El número no se puede haber usado nunca en la organización con ese nombre.
func (s *Service) Publish(ctx context.Context, in Publication) (Package, Version, error) {
	var zero Package
	spec, ok := formats[in.Format]
	switch {
	case !ok:
		return zero, Version{}, invalid("Ese formato de paquete no existe.")
	case !spec.validName(in.Name):
		return zero, Version{}, invalid("El nombre admite minúsculas, números y . _ -, empieza por letra o número y llega a 128 caracteres.")
	case !spec.validVersion(in.Version):
		return zero, Version{}, invalid("«%s» no es un número de versión válido.", clip(in.Version))
	case in.File == nil || in.File.Size == 0:
		return zero, Version{}, invalid("El archivo está vacío.")
	case in.File.Size > spec.maxFile:
		return zero, Version{}, tooBig("El archivo pasa el tope de %s.", human(spec.maxFile))
	case len(in.Manifest) > MaxManifest:
		return zero, Version{}, tooBig("Los metadatos pasan de %s.", human(MaxManifest))
	case len(in.Tags) > MaxTags:
		return zero, Version{}, invalid("Como mucho %d etiquetas.", MaxTags)
	}
	for _, t := range in.Tags {
		if !ValidTag(t) {
			return zero, Version{}, invalid("«%s» no sirve de etiqueta.", clip(t))
		}
	}
	if authz.DiskFull() {
		return zero, Version{}, authz.ErrDiskFull
	}
	readme := in.Readme
	if len(readme) > MaxReadme {
		readme = strings.ToValidUTF8(readme[:MaxReadme], "")
	}
	manifest := in.Manifest
	if len(manifest) == 0 {
		manifest = json.RawMessage(`{}`)
	}
	defer s.lock(in.Project.OrgID, in.Format, in.Name)()

	id := uuid.New()
	key := filepath.Join("packages", in.Project.ID.String(), id.String())
	final := filepath.Join(s.dir, key)
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return zero, Version{}, err
	}
	if err := os.Rename(in.File.path, final); err != nil {
		return zero, Version{}, err
	}
	in.File.release() // se cambia lo apartado por lo que ocupa: la comprobación que manda es la de ReserveStorage

	var pkg Package
	err := s.Storage.ReserveStorage(ctx, store.New(s.db), in.Project.OrgID, in.File.Size, func(ctx context.Context, _ store.Querier) error {
		tx, err := db.Begin(ctx, s.pool)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
		if pkg, err = s.insert(ctx, tx, in, id, key, readme, manifest); err != nil {
			return err
		}
		return tx.Commit(ctx)
	})
	if err != nil {
		_ = os.Remove(final)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			return zero, Version{}, conflict("La versión %s de «%s» ya se usó: no se sobrescribe, ni siquiera si se retiró. Sube el número.", in.Version, in.Name)
		}
		return zero, Version{}, err
	}
	vs, err := s.Versions(ctx, pkg.ID)
	if err != nil {
		return pkg, Version{}, err
	}
	v, _ := Find(vs, in.Version)
	if s.OnPublish != nil {
		s.OnPublish(ctx, in.Project, pkg, v)
	}
	s.prune(ctx, in.Project, pkg, vs)
	return pkg, v, nil
}

func (s *Service) insert(ctx context.Context, tx pgx.Tx, in Publication, fileID uuid.UUID, key, readme string, manifest json.RawMessage) (Package, error) {
	// Dos procesos con el mismo nombre nuevo, o el mismo proyecto llenando su tope, de uno en uno.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "packages:"+in.Project.ID.String()); err != nil {
		return Package{}, err
	}
	pkg, err := scanPackage(tx.QueryRow(ctx, `SELECT `+pkgColumns+` FROM packages WHERE org_id = $1 AND format = $2 AND name = $3 FOR UPDATE`,
		in.Project.OrgID, in.Format, in.Name))
	switch {
	case errors.Is(err, ErrNotFound):
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM packages WHERE project_id = $1`, in.Project.ID).Scan(&n); err != nil {
			return pkg, err
		}
		if n >= MaxPerProject {
			return pkg, invalid("Un proyecto admite hasta %d paquetes.", MaxPerProject)
		}
		// Un nombre que ya publicó algo no pasa a otro proyecto, tampoco si el suyo se borró: quien lo instala confía en él.
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM package_numbers WHERE org_id = $1 AND format = $2 AND name = $3)`,
			in.Project.OrgID, in.Format, in.Name).Scan(&used); err != nil {
			return pkg, err
		}
		if used {
			return pkg, ErrTaken
		}
		pkg, err = scanPackage(tx.QueryRow(ctx, `INSERT INTO packages (project_id, format, name) VALUES ($1, $2, $3)
			ON CONFLICT DO NOTHING RETURNING `+pkgColumns, in.Project.ID, in.Format, in.Name))
		if errors.Is(err, ErrNotFound) {
			return pkg, ErrTaken
		}
		if err != nil {
			return pkg, err
		}
	case err != nil:
		return pkg, err
	case pkg.ProjectID != in.Project.ID:
		return pkg, ErrTaken
	}
	// Los topes van sobre lo que se guarda: jsonb escribe los números enteros (`1e308` son 309 cifras).
	var stored int64
	if err := tx.QueryRow(ctx, `SELECT octet_length($1::jsonb::text)`, []byte(manifest)).Scan(&stored); err != nil {
		return pkg, err
	}
	if stored > MaxManifest {
		return pkg, tooBig("Los metadatos pasan de %s.", human(MaxManifest))
	}
	var versions int
	var bytes, meta int64
	err = tx.QueryRow(ctx, `SELECT count(*), coalesce(sum(f.size), 0)::bigint, coalesce(sum(octet_length(v.manifest::text)), 0)::bigint
		FROM package_versions v LEFT JOIN package_files f ON f.version_id = v.id WHERE v.package_id = $1`, pkg.ID).Scan(&versions, &bytes, &meta)
	switch {
	case err != nil:
		return pkg, err
	case versions >= MaxVersions:
		return pkg, invalid("Un paquete admite hasta %d versiones, contando las retiradas.", MaxVersions)
	case bytes+in.File.Size > MaxPackageBytes:
		return pkg, tooBig("Este paquete llegaría a más de %s: retira versiones viejas o pon cuántas conservar.", human(MaxPackageBytes))
	case meta+stored > MaxManifestTotal:
		return pkg, tooBig("Los metadatos de todas las versiones pasarían de %s: retira versiones viejas.", human(MaxManifestTotal))
	}
	// La fila del número es la que impide reutilizarlo: su clave duplicada sale como conflicto.
	if _, err := tx.Exec(ctx, `INSERT INTO package_numbers (org_id, format, name, version) VALUES ($1, $2, $3, $4)`,
		in.Project.OrgID, in.Format, in.Name, in.Version); err != nil {
		return pkg, err
	}
	var version uuid.UUID
	var by *uuid.UUID
	if in.ByID != uuid.Nil {
		by = &in.ByID
	}
	if err := tx.QueryRow(ctx, `INSERT INTO package_versions (package_id, version, tx, tx_declared, manifest, published_by, published_by_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, pkg.ID, in.Version, int64(in.Tx), in.TxDeclared, []byte(manifest), in.By, by).Scan(&version); err != nil {
		return pkg, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO package_files (id, version_id, name, size, sha1, sha256, sha512, storage_key) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		fileID, version, in.Filename, in.File.Size, in.File.SHA1, in.File.SHA256, in.File.SHA512, key); err != nil {
		return pkg, err
	}
	tags := in.Tags
	if len(tags) == 0 {
		tags = []string{"latest"}
	}
	for _, t := range tags {
		if err := setTag(ctx, tx, pkg.ID, t, version); err != nil {
			return pkg, err
		}
	}
	// Sin ninguna `latest` (primera publicación con otra etiqueta), `npm install` no encontraría nada.
	if _, err := tx.Exec(ctx, `INSERT INTO package_tags (package_id, tag, version_id) VALUES ($1, 'latest', $2) ON CONFLICT DO NOTHING`, pkg.ID, version); err != nil {
		return pkg, err
	}
	// El README que se enseña es el de la última publicación que traiga uno.
	_, err = tx.Exec(ctx, `UPDATE packages SET rev = rev + 1, updated_at = now(), readme = CASE WHEN $2 = '' THEN readme ELSE $2 END WHERE id = $1`, pkg.ID, readme)
	return pkg, err
}

type execer interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func setTag(ctx context.Context, q execer, pkg uuid.UUID, tag string, version uuid.UUID) error {
	_, err := q.Exec(ctx, `INSERT INTO package_tags (package_id, tag, version_id) VALUES ($1, $2, $3)
		ON CONFLICT (package_id, tag) DO UPDATE SET version_id = EXCLUDED.version_id`, pkg, tag, version)
	return err
}

// SetTag apunta la etiqueta a una versión vigente.
func (s *Service) SetTag(ctx context.Context, pkg Package, tag, version string) error {
	if !ValidTag(tag) {
		return invalid("«%s» no sirve de etiqueta: empieza por letra y no parece un número de versión.", clip(tag))
	}
	defer s.lock(pkg.OrgID, pkg.Format, pkg.Name)()
	vs, err := s.Versions(ctx, pkg.ID)
	if err != nil {
		return err
	}
	v, ok := Find(vs, version)
	if !ok || !v.Retracted.IsZero() {
		return fail(http.StatusNotFound, "not_found", "No hay una versión vigente %s.", clip(version))
	}
	n, moving := 0, false
	for _, o := range vs {
		n += len(o.Tags)
		moving = moving || slices.Contains(o.Tags, tag)
	}
	if n >= MaxTags && !moving {
		return invalid("Como mucho %d etiquetas por paquete.", MaxTags)
	}
	if err := setTag(ctx, s.db, pkg.ID, tag, v.ID); err != nil {
		return err
	}
	return s.bump(ctx, pkg.ID)
}

// DeleteTag quita una etiqueta. `latest` no se quita: se mueve.
func (s *Service) DeleteTag(ctx context.Context, pkg Package, tag string) error {
	if tag == "latest" {
		return invalid("«latest» no se quita: apúntala a otra versión.")
	}
	defer s.lock(pkg.OrgID, pkg.Format, pkg.Name)()
	res, err := s.db.Exec(ctx, `DELETE FROM package_tags WHERE package_id = $1 AND tag = $2`, pkg.ID, tag)
	if err != nil {
		return err
	}
	if res.RowsAffected() == 0 {
		return fail(http.StatusNotFound, "not_found", "Este paquete no tiene esa etiqueta.")
	}
	return s.bump(ctx, pkg.ID)
}

func (s *Service) bump(ctx context.Context, pkg uuid.UUID) error {
	_, err := s.db.Exec(ctx, `UPDATE packages SET rev = rev + 1, updated_at = now() WHERE id = $1`, pkg)
	return err
}

// Retract retira una versión: borra su archivo y sus metadatos y deja la lápida del número.
func (s *Service) Retract(ctx context.Context, p store.Project, pkg Package, version, by string) error {
	defer s.lock(pkg.OrgID, pkg.Format, pkg.Name)()
	return s.retract(ctx, p, pkg, version, by)
}

func (s *Service) retract(ctx context.Context, p store.Project, pkg Package, version, by string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var id uuid.UUID
	err = tx.QueryRow(ctx, `UPDATE package_versions SET retracted_at = now(), retracted_by = $3, manifest = '{}'
		WHERE package_id = $1 AND version = $2 AND retracted_at IS NULL RETURNING id`, pkg.ID, version, by).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return fail(http.StatusNotFound, "not_found", "No hay una versión vigente %s.", clip(version))
	}
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `DELETE FROM package_files WHERE version_id = $1 RETURNING storage_key`, id)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	res, err := tx.Exec(ctx, `DELETE FROM package_tags WHERE version_id = $1 AND tag = 'latest'`, id)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM package_tags WHERE version_id = $1`, id); err != nil {
		return err
	}
	if res.RowsAffected() > 0 { // latest pasa a la mayor que quede
		rows, err := tx.Query(ctx, `SELECT id, version FROM package_versions WHERE package_id = $1 AND retracted_at IS NULL ORDER BY published_at DESC`, pkg.ID)
		if err != nil {
			return err
		}
		left, err := pgx.CollectRows(rows, pgx.RowToStructByPos[idVersion])
		if err != nil {
			return err
		}
		if best, ok := newest(pkg.Format, left); ok {
			if err := setTag(ctx, tx, pkg.ID, "latest", best); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE packages SET rev = rev + 1, updated_at = now(),
		readme = CASE WHEN EXISTS (SELECT 1 FROM package_versions WHERE package_id = $1 AND retracted_at IS NULL) THEN readme ELSE '' END
		WHERE id = $1`, pkg.ID); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	for _, k := range keys {
		_ = os.Remove(filepath.Join(s.dir, k))
	}
	if s.OnRetract != nil {
		s.OnRetract(ctx, p, pkg, version, by)
	}
	return nil
}

// RetractOthers retira las versiones vigentes que no estén en kept (`npm unpublish paquete@versión`). rev es el índice que
// vio quien pide: se compara con el cerrojo tomado, porque un índice viejo no nombra lo publicado después.
func (s *Service) RetractOthers(ctx context.Context, p store.Project, pkg Package, rev string, kept map[string]bool, by string) error {
	defer s.lock(pkg.OrgID, pkg.Format, pkg.Name)()
	cur, err := s.Get(ctx, pkg.OrgID, pkg.Format, pkg.Name)
	if err != nil {
		return err
	}
	if rev != strconv.FormatInt(cur.Rev, 10) {
		return ErrStale
	}
	vs, err := s.Versions(ctx, pkg.ID)
	if err != nil {
		return err
	}
	for _, v := range vs {
		if !kept[v.Version] && v.Retracted.IsZero() {
			if err := s.retract(ctx, p, pkg, v.Version, by); err != nil {
				return err
			}
		}
	}
	return nil
}

type idVersion struct {
	ID      uuid.UUID
	Version string
}

// newest elige a qué apunta latest: en npm, la mayor sin sufijo de preliminar (si todas lo llevan, la mayor); en los demás, la
// publicada más tarde (la lista llega en ese orden).
func newest(f string, list []idVersion) (uuid.UUID, bool) {
	if len(list) == 0 {
		return uuid.Nil, false
	}
	if f == NPM {
		sort.SliceStable(list, func(i, j int) bool {
			a, b := prerelease(list[i].Version), prerelease(list[j].Version)
			if a != b {
				return b
			}
			return CompareSemver(list[i].Version, list[j].Version) > 0
		})
	}
	return list[0].ID, true
}

// SetKeep fija cuántas versiones vigentes conservar (0: todas) y aplica la regla.
func (s *Service) SetKeep(ctx context.Context, p store.Project, pkg Package, keep int, by string) error {
	if keep < 0 || keep > MaxVersions {
		return invalid("Cuántas conservar va de 1 a %d; 0 las conserva todas.", MaxVersions)
	}
	defer s.lock(pkg.OrgID, pkg.Format, pkg.Name)()
	if _, err := s.db.Exec(ctx, `UPDATE packages SET keep_versions = nullif($2::int, 0), updated_at = now() WHERE id = $1`, pkg.ID, keep); err != nil {
		return err
	}
	pkg.Keep = keep
	vs, err := s.Versions(ctx, pkg.ID)
	if err != nil {
		return err
	}
	for _, v := range Excess(vs, keep) {
		if err := s.retract(ctx, p, pkg, v, by); err != nil {
			return err
		}
	}
	return nil
}

// Excess son las versiones que sobran al conservar `keep`: las vigentes más viejas. Una con etiqueta no se retira sola y no
// cuenta. vs llega con la más nueva primero.
func Excess(vs []Version, keep int) []string {
	if keep <= 0 {
		return nil
	}
	var out []string
	kept := 0
	for _, v := range vs {
		switch {
		case !v.Retracted.IsZero() || len(v.Tags) > 0:
		case kept < keep:
			kept++
		default:
			out = append(out, v.Version)
		}
	}
	return out
}

// prune aplica la regla tras publicar; quien mantiene la eligió, así que se firma como jighub.
func (s *Service) prune(ctx context.Context, p store.Project, pkg Package, vs []Version) {
	for _, v := range Excess(vs, pkg.Keep) {
		if err := s.retract(ctx, p, pkg, v, "jighub (conservar las últimas)"); err != nil {
			logWarn(ctx, "no se pudo retirar una versión vieja", err)
			return
		}
	}
}

func clip(s string) string {
	if r := []rune(s); len(r) > 80 {
		return string(r[:80]) + "…"
	}
	return s
}

func human(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%d GiB", n>>30)
	case n >= 1<<20:
		return fmt.Sprintf("%d MiB", n>>20)
	}
	return fmt.Sprintf("%d KiB", n>>10)
}
