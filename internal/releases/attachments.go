package releases

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/authz"
	"jighub/internal/nombres"
	"jighub/internal/papelera"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// Topes de los adjuntos manuales. Se cambian aquí.
const (
	MaxAttachmentSize        int64 = 256 << 20 // por archivo
	MaxAttachmentsPerRelease int64 = 1 << 30   // suma de los adjuntos de una versión
	MaxAttachmentCount             = 100       // archivos por versión
)

// Attachment es un archivo que una persona subió a mano a una versión (un binario compilado, una firma…).
type Attachment struct {
	ID         uuid.UUID
	Name       string
	Mime       string
	Size       int64
	SHA256     string
	UploadedBy string
	UploadedAt time.Time
	Downloads  int64
}

func (s *Service) attachmentDir(projectID, relID uuid.UUID) string {
	return filepath.Join(s.dir, "releases", projectID.String(), relID.String(), "adjuntos")
}

// CleanAttachmentName deja el nombre de descarga de un adjunto: sin carpetas, sin caracteres de control ni invisibles, hasta 200 caracteres.
func CleanAttachmentName(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", failEntregaATexto(textos.EntregaANombreInvalido)
	}
	raw = strings.ReplaceAll(raw, `\`, "/")
	name := strings.TrimSpace(path.Base(raw))
	if nombres.Hidden(name) {
		return "", failEntregaATexto(textos.EntregaANombreInvisibles)
	}
	switch {
	case name == "" || name == "." || name == "/" || name == "..":
		return "", failEntregaATexto(textos.EntregaASinNombre)
	case len([]rune(name)) > 200:
		return "", failEntregaATexto(textos.EntregaANombreLargo)
	case strings.HasSuffix(strings.ToLower(name), ".sha256"):
		return "", failEntregaATexto(textos.EntregaANombreSha256)
	}
	return name, nil
}

// diskCut corta la subida si el disco se marca como lleno mientras el archivo llega: lo que empezó antes no lo sigue llenando. Es
// el mismo corte por trozos que «subir archivos» hace en la web; lo recibido a medias se borra.
type diskCut struct{ r io.Reader }

func (d diskCut) Read(p []byte) (int, error) {
	n, err := d.r.Read(p)
	if authz.DiskFull() {
		return 0, authz.ErrDiskFull
	}
	return n, err
}

// activeTypes son tipos que un navegador ejecutaría o interpretaría: un adjunto nunca los declara, se sirve como binario.
var activeTypes = map[string]bool{
	"text/html": true, "application/xhtml+xml": true, "image/svg+xml": true, "text/xml": true, "application/xml": true,
	"text/javascript": true, "application/javascript": true, "text/css": true, "application/x-shockwave-flash": true,
}

var knownTypes = map[string]string{
	".zip": "application/zip", ".gz": "application/gzip", ".tgz": "application/gzip", ".tar": "application/x-tar", ".xz": "application/x-xz",
	".bz2": "application/x-bzip2", ".zst": "application/zstd", ".7z": "application/x-7z-compressed", ".deb": "application/vnd.debian.binary-package",
	".rpm": "application/x-rpm", ".dmg": "application/x-apple-diskimage", ".pkg": "application/octet-stream", ".msi": "application/x-msi",
	".exe": "application/vnd.microsoft.portable-executable", ".apk": "application/vnd.android.package-archive", ".jar": "application/java-archive",
	".whl": "application/zip", ".wasm": "application/wasm", ".pdf": "application/pdf", ".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8",
	".json": "application/json", ".sig": "application/pgp-signature", ".asc": "application/pgp-signature", ".sbom": "application/json",
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
}

// AttachmentMime es el tipo MIME que se guarda y se sirve para un nombre de archivo, por su extensión.
func AttachmentMime(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	t, ok := knownTypes[ext]
	if !ok {
		t = mime.TypeByExtension(ext)
	}
	if t == "" {
		return "application/octet-stream"
	}
	if base, _, err := mime.ParseMediaType(t); err != nil || activeTypes[base] {
		return "application/octet-stream"
	}
	return t
}

func (s *Service) attachmentFromRow(id uuid.UUID, name, mimeType string, size int64, sum, by string, at time.Time, downloads int64) Attachment {
	return Attachment{ID: id, Name: name, Mime: mimeType, Size: size, SHA256: sum, UploadedBy: by, UploadedAt: at, Downloads: downloads}
}

// Attachments lista los adjuntos de una versión, por nombre.
func (s *Service) Attachments(ctx context.Context, relID uuid.UUID) ([]Attachment, error) {
	rows, err := s.q.ListReleaseAttachments(ctx, relID)
	if err != nil {
		return nil, err
	}
	out := make([]Attachment, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.attachmentFromRow(r.ID, r.Name, r.Mime, r.Size, r.Sha256, r.UploadedBy, r.UploadedAt.Time, r.Downloads))
	}
	return out, nil
}

// AddAttachment guarda lo que viene de r como adjunto de la versión, sin cargarlo en memoria: va a un archivo temporal mientras se
// calcula su SHA-256 y, si cabe en los topes, se renombra. Deja también `<id>.sha256` al lado.
func (s *Service) AddAttachment(ctx context.Context, p store.Project, rel Release, who trunks.Actor, rawName string, r io.Reader) (Attachment, error) {
	return s.addAttachment(ctx, p, rel, who, rawName, r, attachmentLimits{MaxAttachmentSize, MaxAttachmentsPerRelease, MaxAttachmentCount})
}

// ReplaceAttachment es AddAttachment, pero si ya hay un adjunto con ese nombre lo cambia por el que llega. El viejo se sigue
// bajando hasta que el nuevo está entero y guardado: una subida que falla no deja la versión sin archivo. El adjunto conserva su
// nombre, aunque el nuevo llegue con otras mayúsculas: el contador de descargas va por nombre.
func (s *Service) ReplaceAttachment(ctx context.Context, p store.Project, rel Release, who trunks.Actor, rawName string, r io.Reader) (Attachment, error) {
	return s.putAttachment(ctx, p, rel, who, rawName, r, attachmentLimits{MaxAttachmentSize, MaxAttachmentsPerRelease, MaxAttachmentCount}, true)
}

// AttachmentNamed es el adjunto de la versión con ese nombre (sin distinguir mayúsculas); ErrNotFound si no hay.
func (s *Service) AttachmentNamed(ctx context.Context, rel Release, name string) (Attachment, error) {
	row, err := s.q.GetReleaseAttachmentByName(ctx, store.GetReleaseAttachmentByNameParams{ReleaseID: rel.ID, Lower: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return Attachment{}, ErrNotFound
	}
	if err != nil {
		return Attachment{}, err
	}
	return s.attachmentFromRow(row.ID, row.Name, row.Mime, row.Size, row.Sha256, row.UploadedBy, row.UploadedAt.Time, row.Downloads), nil
}

// attachmentLimits son los topes que aplica addAttachment (las pruebas usan unos chicos).
type attachmentLimits struct {
	file, total int64
	count       int64
}

func (s *Service) addAttachment(ctx context.Context, p store.Project, rel Release, who trunks.Actor, rawName string, r io.Reader, lim attachmentLimits) (Attachment, error) {
	return s.putAttachment(ctx, p, rel, who, rawName, r, lim, false)
}

func (s *Service) putAttachment(ctx context.Context, p store.Project, rel Release, who trunks.Actor, rawName string, r io.Reader, lim attachmentLimits, replace bool) (Attachment, error) {
	if authz.DiskFull() {
		return Attachment{}, authz.ErrDiskFull
	}
	// Antes de recibir, para no gastar la subida; la comprobación que manda es la de abajo, con el archivo ya entero.
	if err := s.guardPublished(ctx, p, who, rel); err != nil {
		return Attachment{}, err
	}
	name, err := CleanAttachmentName(rawName)
	if err != nil {
		return Attachment{}, err
	}
	for _, f := range Formats {
		if strings.EqualFold(name, AssetName(p.Slug, rel.Tag, f)) {
			return Attachment{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaANombreGenerado.T(ctx, name) })
		}
	}
	var oldSize int64 // lo que ocupa el que se va a reemplazar
	replacing := false
	if old, err := s.q.GetReleaseAttachmentByName(ctx, store.GetReleaseAttachmentByNameParams{ReleaseID: rel.ID, Lower: name}); err == nil {
		if !replace {
			return Attachment{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaAYaHayBorralo.T(ctx, name) })
		}
		replacing, oldSize = true, old.Size
	}
	use, err := s.q.ReleaseAttachmentsUsage(ctx, rel.ID)
	if err != nil {
		return Attachment{}, err
	}
	if use.N >= lim.count && !replacing {
		return Attachment{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaAMaxAdjuntos.T(ctx, lim.count) })
	}
	room := lim.total - use.Used + oldSize
	if room <= 0 {
		return Attachment{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaATopeAdjuntos.T(ctx, HumanBytes(lim.total)) })
	}
	limit, perFile := lim.file, true
	if room < limit {
		limit, perFile = room, false
	}
	// El sitio se aparta antes de leer: muchas subidas a la vez no llenan el disco con archivos que luego no caben.
	release, err := s.Storage.Reserve(ctx, p.OrgID, sizeOf(r, limit))
	if err != nil {
		return Attachment{}, err
	}
	defer release()
	dir := s.attachmentDir(p.ID, rel.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Attachment{}, err
	}
	id := uuid.New()
	final := filepath.Join(dir, id.String())
	part := final + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
	if err != nil {
		return Attachment{}, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(diskCut{r}, limit+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(part)
		return Attachment{}, err
	}
	switch {
	case n == 0:
		_ = os.Remove(part)
		return Attachment{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaAAdjuntoVacio.T(ctx, name) })
	case n > limit && perFile:
		_ = os.Remove(part)
		return Attachment{}, failEntregaA(func(ctx context.Context) string {
			return textos.EntregaAAdjuntoGrande.T(ctx, name, HumanBytes(lim.file))
		})
	case n > limit:
		_ = os.Remove(part)
		return Attachment{}, failEntregaA(func(ctx context.Context) string {
			return textos.EntregaAAdjuntoNoCabe.T(ctx, name, HumanBytes(room), HumanBytes(lim.total))
		})
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if err := os.Rename(part, final); err != nil {
		_ = os.Remove(part)
		return Attachment{}, err
	}
	removeFiles := func() { _ = os.Remove(final); _ = os.Remove(final + ".sha256") }
	if err := os.WriteFile(final+".sha256", []byte(sum+"  "+name+"\n"), 0o644); err != nil {
		removeFiles()
		return Attachment{}, err
	}
	key := filepath.Join("releases", p.ID.String(), rel.ID.String(), "adjuntos", id.String())
	var row store.ReleaseAttachment
	release() // se cambia lo apartado por lo que de verdad ocupa; la comprobación que manda es la de abajo
	// Otras subidas a esta versión pueden haber entrado mientras llegaba esta. De una en una: el tope de cantidad se mira otra vez
	// y la suma de InsertReleaseAttachment ve las anteriores ya escritas.
	defer s.lockTag(p.ID, rel.Tag)()
	// Mientras llegaba, el borrador pudo publicarse, o cambiar los nombres protegidos o el papel de quien sube.
	cur, err := s.Get(ctx, p.ID, rel.Tag)
	if err == nil && cur.ID != rel.ID {
		err = ErrNotFound
	}
	if err == nil {
		err = s.guardPublished(ctx, p, who, cur)
	}
	if err != nil {
		removeFiles()
		return Attachment{}, err
	}
	if use, err = s.q.ReleaseAttachmentsUsage(ctx, rel.ID); err != nil {
		removeFiles()
		return Attachment{}, err
	}
	// Lo que haya ahora con ese nombre: pudo entrar o borrarse mientras llegaba este. Con lockTag puesto ya no cambia.
	var oldKey string
	replacing, oldSize = false, 0
	if replace {
		old, err := s.q.GetReleaseAttachmentByName(ctx, store.GetReleaseAttachmentByNameParams{ReleaseID: rel.ID, Lower: name})
		switch {
		case err == nil:
			replacing, oldSize, oldKey = true, old.Size, old.StorageKey
			if old.Name != name {
				name = old.Name
				if err := os.WriteFile(final+".sha256", []byte(sum+"  "+name+"\n"), 0o644); err != nil {
					removeFiles()
					return Attachment{}, err
				}
			}
		case !errors.Is(err, pgx.ErrNoRows):
			removeFiles()
			return Attachment{}, err
		}
	}
	if use.N >= lim.count && !replacing {
		removeFiles()
		return Attachment{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaAMaxAdjuntos.T(ctx, lim.count) })
	}
	// Al reemplazar solo se apunta lo que crece. Si quien reemplaza es un agente, el viejo va a la papelera y sigue ocupando.
	keepOld := replacing && who.Kind == "agent"
	if keepOld {
		oldKey, oldSize = "", 0
	}
	err = s.Storage.ReserveStorage(ctx, s.q, p.OrgID, max(n-oldSize, 0), func(ctx context.Context, q store.Querier) (err error) {
		if keepOld {
			if err := s.trashAttachment(ctx, p, who, rel.ID, name); err != nil {
				return err
			}
		} else if replacing {
			row, err = q.ReplaceReleaseAttachment(ctx, store.ReplaceReleaseAttachmentParams{
				ID: id, ReleaseID: rel.ID, Name: name, Mime: AttachmentMime(name), Size: n, Sha256: sum, StorageKey: key, UploadedBy: who.Name, UploadedByID: who.ID, MaxTotal: lim.total,
			})
			return err
		}
		row, err = q.InsertReleaseAttachment(ctx, store.InsertReleaseAttachmentParams{
			ID: id, ReleaseID: rel.ID, Name: name, Mime: AttachmentMime(name), Size: n, Sha256: sum, StorageKey: key, UploadedBy: who.Name, UploadedByID: who.ID, MaxTotal: lim.total,
		})
		return err
	})
	if err != nil {
		removeFiles()
		var pe *pgconn.PgError
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return Attachment{}, failEntregaA(func(ctx context.Context) string {
				return textos.EntregaAAdjuntoSeLleno.T(ctx, name, HumanBytes(lim.total))
			})
		case errors.As(err, &pe) && pe.Code == "23505":
			return Attachment{}, failEntregaA(func(ctx context.Context) string { return textos.EntregaAYaHayAdjunto.T(ctx, name) })
		}
		return Attachment{}, err
	}
	if oldKey != "" { // la fila ya apunta al nuevo: lo viejo no lo alcanza nadie
		gone := filepath.Join(s.dir, oldKey)
		_ = os.Remove(gone)
		_ = os.Remove(gone + ".sha256")
	}
	s.edited(ctx, p, cur, who, "assets")
	return s.attachmentFromRow(row.ID, row.Name, row.Mime, row.Size, row.Sha256, row.UploadedBy, row.UploadedAt.Time, 0), nil
}

// OpenAttachment abre un adjunto por su nombre.
func (s *Service) OpenAttachment(ctx context.Context, rel Release, name string) (*os.File, Attachment, error) {
	if strings.ContainsAny(name, `/\`) || name == "" {
		return nil, Attachment{}, ErrNotFound
	}
	row, err := s.q.GetReleaseAttachmentByName(ctx, store.GetReleaseAttachmentByNameParams{ReleaseID: rel.ID, Lower: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, Attachment{}, ErrNotFound
	}
	if err != nil {
		return nil, Attachment{}, err
	}
	att := s.attachmentFromRow(row.ID, row.Name, row.Mime, row.Size, row.Sha256, row.UploadedBy, row.UploadedAt.Time, row.Downloads)
	f, err := os.Open(filepath.Join(s.dir, row.StorageKey))
	if err != nil {
		return nil, att, failEntregaATexto(textos.EntregaAAdjuntoNoEnDisco)
	}
	return f, att, nil
}

// trashAttachment manda a la papelera el adjunto de ese nombre; sus archivos y su contador de descargas se quedan.
func (s *Service) trashAttachment(ctx context.Context, p store.Project, who trunks.Actor, relID uuid.UUID, name string) error {
	old, err := s.q.GetReleaseAttachmentByName(ctx, store.GetReleaseAttachmentByNameParams{ReleaseID: relID, Lower: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	what := papelera.What{Kind: papelera.ReleaseAttachment, ID: old.ID, Org: p.OrgID, Project: p.ID, Bytes: old.Size}
	return s.trash(ctx, who, what, func(ctx context.Context, q *store.Queries) error {
		_, err := q.DeleteReleaseAttachment(ctx, store.DeleteReleaseAttachmentParams{ReleaseID: relID, ID: old.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
}

// DeleteAttachment borra un adjunto (su fila, sus archivos y su contador de descargas). El de un agente va a la papelera.
func (s *Service) DeleteAttachment(ctx context.Context, p store.Project, who trunks.Actor, rel Release, id uuid.UUID) error {
	defer s.lockTag(p.ID, rel.Tag)()
	rel, err := s.Get(ctx, p.ID, rel.Tag) // pudo publicarse desde que la leyó quien llama
	if err != nil {
		return err
	}
	if err := s.guardPublished(ctx, p, who, rel); err != nil {
		return err
	}
	if who.Kind == "agent" {
		list, err := s.q.ListReleaseAttachments(ctx, rel.ID)
		if err != nil {
			return err
		}
		for _, a := range list {
			if a.ID == id {
				return s.trashAttachment(ctx, p, who, rel.ID, a.Name)
			}
		}
		return ErrNotFound
	}
	row, err := s.q.DeleteReleaseAttachment(ctx, store.DeleteReleaseAttachmentParams{ReleaseID: rel.ID, ID: id})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	file := filepath.Join(s.dir, row.StorageKey)
	_ = os.Remove(file)
	_ = os.Remove(file + ".sha256")
	_ = s.q.DeleteReleaseDownload(ctx, store.DeleteReleaseDownloadParams{ReleaseID: rel.ID, Name: row.Name})
	s.edited(ctx, p, rel, who, "assets")
	return nil
}

// CountDownload suma una descarga completa de un archivo de la versión (generado o adjunto). Solo cuenta; no guarda quién.
func (s *Service) CountDownload(ctx context.Context, relID uuid.UUID, name string) {
	_ = s.q.CountReleaseDownload(ctx, store.CountReleaseDownloadParams{ReleaseID: relID, Name: name})
}

// DownloadCounts son las descargas de cada archivo de la versión, por nombre.
func (s *Service) DownloadCounts(ctx context.Context, relID uuid.UUID) map[string]int64 {
	out := map[string]int64{}
	rows, err := s.q.ReleaseDownloadCounts(ctx, relID)
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[r.Name] = r.Count
	}
	return out
}

// HumanBytes escribe un tamaño en B, KiB, MiB o GiB con un decimal como mucho («256 MiB», «1.5 GiB»).
func HumanBytes(n int64) string {
	unit, div := "B", int64(1)
	switch {
	case n >= 1<<30:
		unit, div = "GiB", 1<<30
	case n >= 1<<20:
		unit, div = "MiB", 1<<20
	case n >= 1<<10:
		unit, div = "KiB", 1<<10
	}
	if div == 1 {
		return strconv.FormatInt(n, 10) + " B"
	}
	v := strconv.FormatFloat(float64(n)/float64(div), 'f', 1, 64)
	return strings.TrimSuffix(v, ".0") + " " + unit
}
