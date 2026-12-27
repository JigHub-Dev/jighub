package packages

// Contenedores (opencontainers/distribution-spec). Una versión es el digest de un manifiesto y su archivo son los bytes
// exactos que se subieron; las etiquetas de docker son etiquetas del paquete. Las capas van aparte (oci_capas.go), una sola
// vez por contenido.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// OCI es el formato de contenedores.
const OCI = "oci"

// Topes de contenedores. Por imagen rige además MaxPackageBytes, contando cada capa una vez.
const (
	MaxOCIBlob     int64 = 2 << 30
	MaxOCIManifest int64 = 4 << 20 // lo que la especificación pide admitir al menos
	MaxOCITags           = 500     // por imagen
	maxOCIRefs           = 1000    // capas o manifiestos que nombra un manifiesto
)

// Los tipos de manifiesto que se admiten.
const (
	ociImage    = "application/vnd.oci.image.manifest.v1+json"
	ociIndex    = "application/vnd.oci.image.index.v1+json"
	dockerImage = "application/vnd.docker.distribution.manifest.v2+json"
	dockerList  = "application/vnd.docker.distribution.manifest.list.v2+json"
)

var (
	ociNameRe   = regexp.MustCompile(`^[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*$`)
	ociTagRe    = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,63}$`)
	ociDigestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// Una etiqueta así es un número de versión: no se mueve a otra imagen.
	ociFixedRe = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z._-]+)?$`)
)

func init() {
	formats[OCI] = format{
		validName:    func(n string) bool { return len(n) <= 128 && ociNameRe.MatchString(n) },
		validVersion: ValidDigest,
		validTag:     ociTagRe.MatchString,
		maxFile:      MaxOCIManifest,
		maxTags:      MaxOCITags,
		help:         ociHelp,
		usage:        ociUsage,
		limits:       "Contenedores: capas de hasta " + human(MaxOCIBlob) + " y manifiestos de " + human(MaxOCIManifest) + "; el tope por paquete cuenta cada capa de la imagen una vez.", // idioma: no (lo recibe el cliente de paquetes o la API)
		keep:         ociKeep,
		dropped:      ociDropped,
	}
}

// ValidDigest dice si es un digest sha256, el único que se admite.
func ValidDigest(d string) bool { return ociDigestRe.MatchString(d) }

// Digest es el digest de un contenido.
func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ShortVersion es el número como se enseña: de un digest, sus primeras cifras.
func ShortVersion(v string) string {
	if ociDigestRe.MatchString(v) {
		return v[:len("sha256:")+12]
	}
	return v
}

func ociFail(status int, code, msg string, a ...any) error { return fail(status, code, msg, a...) }

func manifestInvalid(msg string, a ...any) error {
	return ociFail(http.StatusBadRequest, "MANIFEST_INVALID", msg, a...)
}

type ociDescriptor struct {
	MediaType string `json:"mediaType"`
	Digest    string `json:"digest"`
	Size      int64  `json:"size"`
}

// OCIManifest es lo que se lee de un manifiesto.
type OCIManifest struct {
	MediaType   string
	Index       bool
	Annotations map[string]string
	config      string
	configType  string
	blobs       []ociDescriptor // configuración y capas
	children    []ociDescriptor
}

// ParseOCIManifest comprueba la forma de un manifiesto. contentType es lo que dijo quien lo sube.
func ParseOCIManifest(contentType string, body []byte) (OCIManifest, error) {
	var doc struct {
		SchemaVersion int               `json:"schemaVersion"`
		MediaType     string            `json:"mediaType"`
		Config        *ociDescriptor    `json:"config"`
		Layers        []ociDescriptor   `json:"layers"`
		Manifests     []ociDescriptor   `json:"manifests"`
		Annotations   map[string]string `json:"annotations"`
	}
	var out OCIManifest
	if int64(len(body)) > MaxOCIManifest {
		return out, ociFail(http.StatusRequestEntityTooLarge, "SIZE_INVALID", "El manifiesto pasa de %s.", human(MaxOCIManifest)) // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	if json.Unmarshal(body, &doc) != nil || doc.SchemaVersion != 2 {
		return out, manifestInvalid("El manifiesto no es un JSON de la versión 2 del formato de imágenes.") // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	out.MediaType, _, _ = strings.Cut(contentType, ";")
	out.MediaType = strings.TrimSpace(out.MediaType)
	if out.MediaType == "" {
		out.MediaType = doc.MediaType
	}
	if doc.MediaType != "" && doc.MediaType != out.MediaType {
		return out, manifestInvalid("El «mediaType» del manifiesto no es el del Content-Type.") // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	out.Annotations = doc.Annotations
	switch out.MediaType {
	case ociImage, dockerImage:
		if doc.Config == nil || doc.Manifests != nil {
			return out, manifestInvalid("El manifiesto de una imagen lleva «config» y «layers».") // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		out.config, out.configType = doc.Config.Digest, doc.Config.MediaType
		out.blobs = append(out.blobs, *doc.Config)
		for _, l := range doc.Layers {
			// Las capas «foreign» de Windows no se suben: el cliente las baja de donde diga el manifiesto.
			if !strings.Contains(l.MediaType, "foreign") && !strings.Contains(l.MediaType, "nondistributable") {
				out.blobs = append(out.blobs, l)
			}
		}
	case ociIndex, dockerList:
		if doc.Config != nil || doc.Layers != nil {
			return out, manifestInvalid("Un índice solo lleva «manifests».") // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		out.Index, out.children = true, doc.Manifests
	default:
		return out, manifestInvalid("Tipo de manifiesto no admitido: se aceptan imágenes e índices OCI y de Docker (versión 2).") // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	refs := append(slices.Clone(out.blobs), out.children...)
	if len(refs) > maxOCIRefs {
		return out, manifestInvalid("Un manifiesto nombra como mucho %d capas o manifiestos.", maxOCIRefs) // idioma: no (lo recibe el cliente de paquetes o la API)
	}
	for _, d := range refs {
		if !ociDigestRe.MatchString(d.Digest) || d.Size < 0 {
			return out, ociFail(http.StatusBadRequest, "DIGEST_INVALID", "El manifiesto nombra un digest que no es sha256.") // idioma: no (lo recibe el cliente de paquetes o la API)
		}
	}
	return out, nil
}

// OCIPush es un manifiesto que se sube.
type OCIPush struct {
	Project    store.Project
	Repo       OCIRepo
	Tag        string // vacío: por digest
	Body       []byte
	Manifest   OCIManifest
	Tx         uint64
	TxDeclared bool
	Actor      authz.Actor
	By         string
	ByID       uuid.UUID
	ByAgent    bool
}

// Los manifiestos de un repositorio entran de uno en uno. No es el cerrojo del paquete: Publish lo toma por dentro.
var ociRepoLocks [64]sync.Mutex

// PushManifest guarda un manifiesto y le pone la etiqueta. Volver a subir uno que ya está solo pone la etiqueta.
func (s *Service) PushManifest(ctx context.Context, in OCIPush) (string, error) {
	digest := Digest(in.Body)
	org, name := in.Project.OrgID, in.Repo.Name
	in.Repo.Org, in.Repo.Project = org, in.Project.ID
	m := &ociRepoLocks[stripe(org.String()+"/"+name)]
	m.Lock()
	defer m.Unlock()

	var vs []Version
	pkg, err := s.Get(ctx, org, OCI, name)
	switch {
	case err == nil && pkg.ProjectID != in.Project.ID:
		return "", ErrTaken
	case err == nil:
		if vs, err = s.Versions(ctx, pkg.ID); err != nil {
			return "", err
		}
	case !errors.Is(err, ErrNotFound):
		return "", err
	}
	if in.Tag != "" {
		if !ociTagRe.MatchString(in.Tag) {
			return "", ociFail(http.StatusBadRequest, "MANIFEST_INVALID", "«%s» no sirve de etiqueta: letras, números y . _ -, hasta 64.", clip(in.Tag)) // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		n, moving := 0, false
		for _, v := range vs {
			n += len(v.Tags)
			moving = moving || slices.Contains(v.Tags, in.Tag)
		}
		if n >= MaxOCITags && !moving {
			return "", invalid("Como mucho %d etiquetas por imagen.", MaxOCITags) // idioma: no (lo recibe el cliente de paquetes o la API)
		}
	}

	if v, ok := Find(vs, digest); ok {
		if v.Retracted.IsZero() {
			if !v.Trashed.IsZero() { // el mismo contenido vuelve: sale de la papelera
				if err := s.Untrash(ctx, in.Project, pkg, digest); err != nil {
					return "", err
				}
			}
			if in.Tag == "" || slices.Contains(v.Tags, in.Tag) {
				return digest, nil
			}
			return digest, s.SetTag(ctx, pkg, in.Tag, digest, in.Actor)
		}
		// Retirada: el número es el contenido, así que volver a subirlo no sobrescribe nada. Lo que una persona borró, un
		// agente no lo devuelve.
		if !in.Actor.IsHuman() {
			return "", conflict("Una persona retiró ese manifiesto: un agente no lo vuelve a subir. Cambia la imagen o pídeselo a una persona.") // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		if err := s.forgetRetracted(ctx, pkg, v.ID, digest); err != nil {
			return "", err
		}
	}

	var size int64
	children := []string{}
	for _, d := range in.Manifest.children {
		v, ok := Find(vs, d.Digest)
		if !ok || !v.Retracted.IsZero() {
			return "", ociFail(http.StatusBadRequest, "MANIFEST_BLOB_UNKNOWN", "El índice nombra un manifiesto que no está en esta imagen: súbelo antes (%s).", ShortVersion(d.Digest)) // idioma: no (lo recibe el cliente de paquetes o la API)
		}
		children = append(children, d.Digest)
	}
	for _, d := range in.Manifest.blobs {
		size += d.Size
	}
	if err := s.linkBlobs(ctx, in.Repo, digest, in.Manifest.blobs); err != nil {
		return "", err
	}

	file, err := s.Stage(ctx, org, bytes.NewReader(in.Body), int64(len(in.Body)), MaxOCIManifest)
	if err != nil {
		return "", err
	}
	defer file.Discard()
	fields := map[string]any{"mediaType": in.Manifest.MediaType, "size": size, "children": children}
	if in.Manifest.configType == helmConfig {
		fields["config"] = helmConfig // la web enseña cómo bajarlo con helm: docker no sabe
	}
	summary, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	var tags []string
	if in.Tag != "" {
		tags = []string{in.Tag}
	}
	_, _, err = s.Publish(ctx, Publication{Project: in.Project, Format: OCI, Name: name, Version: digest, Filename: "manifest.json",
		Tx: in.Tx, TxDeclared: in.TxDeclared, Manifest: summary, Tags: tags, By: in.By, ByID: in.ByID, ByAgent: in.ByAgent, File: file})
	if err != nil {
		s.forgetUses(context.WithoutCancel(ctx), in.Repo, digest)
		return "", err
	}
	return digest, nil
}

// forgetRetracted quita la lápida de un manifiesto para poder publicar otra vez el mismo contenido.
func (s *Service) forgetRetracted(ctx context.Context, pkg Package, version uuid.UUID, digest string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, err := tx.Exec(ctx, `DELETE FROM package_versions WHERE id = $1 AND retracted_at IS NOT NULL`, version); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM package_numbers WHERE org_id = $1 AND format = $2 AND name = $3 AND version = $4`,
		pkg.OrgID, OCI, pkg.Name, digest); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// MediaType es el tipo del manifiesto de una versión.
func (s *Service) MediaType(ctx context.Context, version uuid.UUID) (string, error) {
	var out string
	err := s.db.QueryRow(ctx, `SELECT coalesce(manifest->>'mediaType', '') FROM package_versions WHERE id = $1`, version).Scan(&out)
	return out, err
}

// ImageManifest dice si ese tipo es el de una imagen (no un índice): es lo que cuenta como descarga.
func ImageManifest(mediaType string) bool { return mediaType == ociImage || mediaType == dockerImage }

// ociKeep: un manifiesto que un índice vigente nombra no se quita.
func ociKeep(ctx context.Context, s *Service, pkg Package, version string) error {
	var index string
	err := s.db.QueryRow(ctx, `SELECT version FROM package_versions WHERE package_id = $1 AND retracted_at IS NULL AND manifest->'children' ? $2::text LIMIT 1`,
		pkg.ID, version).Scan(&index)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return &Error{Status: http.StatusConflict, Code: codeInUse, Msg: "Ese manifiesto es parte de la imagen " + ShortVersion(index) + " (varias plataformas): quita primero esa."} // idioma: no (lo recibe el cliente de paquetes o la API)
}

const codeInUse = "in_use"

func inUse(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == codeInUse
}

var errFixedTag = &Error{Status: http.StatusConflict, Code: "conflict", Msg: "Esa etiqueta es un número de versión y ya apunta a otra imagen: no se mueve. Sube el número (latest, main o 1.2 sí se mueven)."} // idioma: no (lo recibe el cliente de paquetes o la API)

type rowExecer interface {
	execer
	QueryRow(context.Context, string, ...any) pgx.Row
}

// pinTag ata a su digest una etiqueta con forma de número de versión; solo en contenedores.
func pinTag(ctx context.Context, q rowExecer, pkg uuid.UUID, tag string, version uuid.UUID) error {
	if !ociFixedRe.MatchString(tag) {
		return nil
	}
	var org uuid.UUID
	var format, name, digest, current string
	err := q.QueryRow(ctx, `SELECT k.org_id, k.format, k.name, v.version,
			coalesce((SELECT o.version FROM package_tags t JOIN package_versions o ON o.id = t.version_id WHERE t.package_id = k.id AND t.tag = $3), '')
		FROM packages k JOIN package_versions v ON v.package_id = k.id WHERE k.id = $1 AND v.id = $2`, pkg, version, tag).
		Scan(&org, &format, &name, &digest, &current)
	if err != nil || format != OCI {
		return err
	}
	if current != "" && current != digest {
		return errFixedTag
	}
	if _, err := q.Exec(ctx, `INSERT INTO package_fixed_tags (org_id, name, tag, digest) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`, org, name, tag, digest); err != nil {
		return err
	}
	if err := q.QueryRow(ctx, `SELECT digest FROM package_fixed_tags WHERE org_id = $1 AND name = $2 AND tag = $3`, org, name, tag).Scan(&current); err != nil {
		return err
	}
	if current != digest {
		return errFixedTag
	}
	return nil
}

// ---------- ayuda ----------

func ociHost(base string) string {
	if _, host, ok := strings.Cut(base, "//"); ok {
		return strings.TrimRight(host, "/")
	}
	return strings.TrimRight(base, "/")
}

func ociLogin(host string) string {
	return `echo "$JIGHUB_TOKEN" | docker login ` + host + " -u token --password-stdin"
}

func ociHelp(p Place) Help {
	image := ociHost(p.Base) + "/" + p.Org + "/NOMBRE:VERSION"
	return Help{Label: "contenedores", ConfigName: "terminal", Config: ociLogin(ociHost(p.Base)),
		Publish: "docker build --label jighub.project=" + p.Project + " -t " + image + " .\ndocker push " + image,
		Install: "docker pull " + image}
}

// helmConfig es el tipo de la configuración de un chart de Helm.
const helmConfig = "application/vnd.cncf.helm.config.v1+json"

// helmUsage es cómo bajar un chart. helm etiqueta con la versión del chart y escribe «_» donde esta lleva «+».
func helmUsage(p Place, pkg Package, v Version) (string, string, string) {
	host, plain := ociHost(p.Base), ""
	if strings.HasPrefix(p.Base, "http://") {
		plain = " --plain-http"
	}
	cmd := "helm pull oci://" + host + "/" + p.Org + "/" + pkg.Name
	number := ""
	for _, t := range v.Tags {
		if number == "" || ociFixedRe.MatchString(t) {
			number = t
		}
	}
	if number != "" {
		cmd += " --version " + strings.ReplaceAll(number, "_", "+")
	} else {
		cmd += "@" + v.Version
	}
	if !p.Private {
		return "", "", cmd + plain
	}
	return "terminal", `echo "$JIGHUB_TOKEN" | helm registry login ` + host + " -u token --password-stdin" + plain, cmd + plain
}

func ociUsage(p Place, pkg Package, v Version) (string, string, string) {
	var summary struct {
		Config string `json:"config"`
	}
	if v.Version != "" && json.Unmarshal(v.Manifest, &summary) == nil && summary.Config == helmConfig {
		return helmUsage(p, pkg, v)
	}
	host := ociHost(p.Base)
	image := host + "/" + p.Org + "/" + pkg.Name
	cmd := ""
	if v.Version != "" {
		ref := "@" + v.Version
		// La etiqueta que se lee mejor: un número de versión; si no, cualquiera.
		for _, t := range v.Tags {
			if ref[0] == '@' || ociFixedRe.MatchString(t) {
				ref = ":" + t
			}
		}
		cmd = "docker pull " + image + ref
	}
	if !p.Private {
		return "", "", cmd
	}
	return "terminal", ociLogin(host), cmd
}
