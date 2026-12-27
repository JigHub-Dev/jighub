package wiki

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/gallery"
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/udiff"
)

// FileMIME es el tipo con que se guarda lo que no es imagen (lo que una importación copia del origen): nunca se enseña,
// siempre se descarga. Las imágenes se recodifican al entrar, así que ninguna lleva este.
const FileMIME = "application/octet-stream"

// Image es una imagen o un archivo de la wiki, sin sus bytes. Van juntos: mismo cupo, moderación y borrado.
type Image struct {
	ID         uuid.UUID
	Name, MIME string
	Bytes      int64
	By         string
	ByID       *uuid.UUID
	At         time.Time
}

var errImageOwner = newError(http.StatusForbidden, textos.IssuesDWikiErrImagenDueno)

// ImagePath es cómo se escribe una imagen dentro de una página: relativo, así sigue valiendo si cambian de nombre el
// proyecto o su organización.
func ImagePath(id uuid.UUID) string { return "-/imagen/" + id.String() }

// IsFile dice si no es una imagen.
func (i Image) IsFile() bool { return i.MIME == FileMIME }

// Markdown es la línea que la pone en una página: la imagen se enseña; el archivo es un enlace de descarga.
func (i Image) Markdown() string {
	link := "[" + i.Name + "](" + ImagePath(i.ID) + ")"
	if i.IsFile() {
		return link
	}
	return "!" + link
}

// Attachment es la cabecera Content-Disposition de lo guardado con id cuando no es una imagen, con su nombre de descarga;
// vacía si es una imagen. El permiso lo miran Image y HiddenImage, que van antes.
func (s *Service) Attachment(ctx context.Context, p store.Project, id uuid.UUID, kind string) string {
	if kind != FileMIME {
		return ""
	}
	if name := s.fileName(ctx, p, id); name != "" {
		if d := mime.FormatMediaType("attachment", map[string]string{"filename": name}); d != "" {
			return d
		}
	}
	return "attachment"
}

// fileName es el nombre de descarga de un archivo; vacío si no lo tiene. No mira permisos: van antes.
func (s *Service) fileName(ctx context.Context, p store.Project, id uuid.UUID) string {
	row, err := s.q.GetWikiImageUploader(ctx, store.GetWikiImageUploaderParams{ProjectID: p.ID, ID: id})
	if err != nil || row.FileName == nil {
		return ""
	}
	return *row.FileName
}

// imageName deja un nombre que cabe en `![…]` sin romperlo.
func imageName(v string) string {
	v = strings.Map(func(r rune) rune {
		if udiff.HiddenRune(r) || strings.ContainsRune("[]()\\`<>", r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(v, ""))
	if v = strings.TrimSpace(v); utf8.RuneCountInString(v) > 80 {
		v = string([]rune(v)[:80])
	}
	if v == "" {
		return "imagen"
	}
	return v
}

// AddImage guarda una imagen ya recodificada (gallery.PreparePicture) si caben en los topes del proyecto y del dueño.
func (s *Service) AddImage(ctx context.Context, p store.Project, who Who, name string, pic gallery.Picture) (uuid.UUID, error) {
	return s.add(ctx, p, who, name, pic.MIME, pic.Data, nil)
}

// add es el alta de una imagen o, con file (su nombre de descarga), de un archivo.
func (s *Service) add(ctx context.Context, p store.Project, who Who, name, kind string, data []byte, file *string) (uuid.UUID, error) {
	var id uuid.UUID
	if err := s.canEdit(ctx, p, who); err != nil { // recibir y preparar pudo tardar
		return id, err
	}
	// Cuenta para el ritmo como cualquier escritura; sus bytes los suma el espacio del dueño por la fila.
	if err := s.conv.Charge(ctx, who.conv(), p.ID, 0); err != nil {
		return id, err
	}
	insert := func(ctx context.Context, q store.Querier) (err error) {
		id, err = q.InsertWikiImage(ctx, store.InsertWikiImageParams{ProjectID: p.ID, Name: imageName(name), Mime: kind, Data: data, FileName: file,
			UploadedBy: &who.User.ID, UploadedByName: who.User.Handle, MaxCount: MaxImages, MaxTotal: MaxImageBytes})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrImagesFull
		}
		return err
	}
	if s.Room == nil {
		return id, insert(ctx, s.q)
	}
	err := s.Room.ReserveStorage(ctx, s.q, p.OrgID, int64(len(data)), insert)
	return id, err
}

// Image son los bytes de una imagen, para quien lee el proyecto.
func (s *Service) Image(ctx context.Context, p store.Project, who Who, id uuid.UUID) (mime string, data []byte, err error) {
	if err := s.canRead(ctx, p, who); err != nil {
		return "", nil, err
	}
	row, err := s.q.GetWikiImage(ctx, store.GetWikiImageParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, ErrNotFound
	}
	return row.Mime, row.Data, err
}

// Images son las imágenes de la wiki, las más nuevas primero.
func (s *Service) Images(ctx context.Context, p store.Project, who Who) ([]Image, error) {
	if err := s.canRead(ctx, p, who); err != nil {
		return nil, err
	}
	rows, err := s.q.ListWikiImages(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]Image, 0, len(rows))
	for _, r := range rows {
		out = append(out, Image{ID: r.ID, Name: r.Name, MIME: r.Mime, Bytes: r.Bytes, By: r.UploadedByName, ByID: r.UploadedBy, At: r.UploadedAt.Time})
	}
	return out, nil
}

// DeleteImage borra de verdad una imagen: quien la subió, mientras pueda editar la wiki, o quien modera.
func (s *Service) DeleteImage(ctx context.Context, p store.Project, who Who, id uuid.UUID, ip string) error {
	if err := s.canRead(ctx, p, who); err != nil {
		return err
	}
	if who.Actor.IsAnonymous() || who.User.ID == uuid.Nil || who.User.ID != who.Actor.ID {
		return ErrLogin
	}
	if err := frozen(p); err != nil {
		return err
	}
	row, err := s.q.GetWikiImageUploader(ctx, store.GetWikiImageUploaderParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	own := row.UploadedBy != nil && *row.UploadedBy == who.User.ID
	mod := s.moderator(ctx, p, who)
	if row.Hidden && !mod { // lo oculto no lo borra quien lo subió: quien modera tiene que poder verlo
		return ErrNotFound
	}
	if who.Actor.Token != nil && !s.authz.Can(ctx, who.Actor, authz.ProjectWiki, authz.ProjectRes(p)) || !own && !mod {
		return errImageOwner
	}
	if !mod { // haberla subido no basta: quien ya no puede editar la wiki no la cambia
		if err := s.canEdit(ctx, p, who); err != nil {
			return err
		}
	}
	return s.conv.DocTx(ctx, func(ctx context.Context, q *store.Queries) error {
		n, err := q.DeleteWikiImage(ctx, store.DeleteWikiImageParams{ProjectID: p.ID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if err := audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.WikiImageDelete, ResourceKind: "project", ResourceID: p.ID.String(),
			IP: ip, Detail: map[string]any{"image": id.String()}}.By(who.Actor)); err != nil {
			return err
		}
		return s.conv.Purged.Record(ctx, q, purgados.NewRow(purgados.Image, p.ID, id)) // lo último antes de confirmar
	})
}
