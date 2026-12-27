package conv

// Imágenes de los issues (docs/diseno/IMAGENES-EN-ISSUES.md). El texto las nombra con una ruta relativa, «-/imagen/<id>», que
// en la página del issue lleva a la ruta de su proyecto. La fila guarda los bytes ya recodificados y qué comentario la
// publicó: la ve quien puede leer ese texto, y se va con él.

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// MaxImagesPerComment es cuántas imágenes puede nombrar un comentario o una descripción de issue.
	MaxImagesPerComment = 10
	// MaxImagesPerHour es cuántas sube una persona en una hora.
	MaxImagesPerHour = 60
)

// issueSubject es el tipo de sujeto de los issues, los únicos en los que se suben imágenes; landSubject, el de un cambio, y
// discussionSubject, el de una discusión (en estos dos solo hay lo que copia una migración o llega con un traslado).
const (
	issueSubject      = "issue"
	landSubject       = "land"
	discussionSubject = "discussion"
)

type tooManyImages struct{}

func (tooManyImages) Error() string       { return textos.IssuesDConvMuchasImagenes.En(idioma.ES) }
func (tooManyImages) Texto() idioma.Texto { return textos.IssuesDConvMuchasImagenes }

// Is deja que quien ya trata un texto demasiado largo trate esto igual.
func (tooManyImages) Is(target error) bool { return target == ErrTooLong }

var (
	// ErrImages: más de MaxImagesPerComment.
	ErrImages error = tooManyImages{}
	// ErrImageRate: ya subió MaxImagesPerHour en la última hora.
	ErrImageRate = idioma.NuevoError(counted(textos.IssuesDConvRitmoImagenes, MaxImagesPerHour))
)

var imageRef = regexp.MustCompile(`-/imagen/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

// IssueImagePath es cómo se escribe una imagen en un issue: relativa, así sigue valiendo si cambian de nombre el proyecto o
// su organización, o si el issue se transfiere.
func IssueImagePath(id uuid.UUID) string { return "-/imagen/" + id.String() }

// imageRefs son las imágenes que nombra body, sin repetir.
func imageRefs(body string) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for _, m := range imageRef.FindAllStringSubmatch(body, -1) {
		if id, err := uuid.Parse(m[1]); err == nil && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ImageRefs son las imágenes que nombra un texto de issue (exportar).
func ImageRefs(body string) []uuid.UUID { return imageRefs(body) }

// looseImageRef es cualquier cosa que la ruta de una imagen aceptaría como identificador: con mayúsculas, sin guiones, entre
// llaves, como URN o con la barra escapada.
var looseImageRef = regexp.MustCompile(`(?i)imagen(?:/|%2f)(?:urn(?::|%3a)uuid(?::|%3a)|\{|%7b)?([0-9a-f]{8}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{4}-?[0-9a-f]{12})(?:\}|%7d)?`)

// lostImage es lo que queda donde había una imagen que no llegó: no lleva identificador y ninguna ruta lo sirve.
const lostImage = "imagen-no-disponible"

// RewriteImageRefs reescribe un texto que viene de fuera (importar issues): to dice qué imagen de aquí es cada una del origen.
// Las que no tienen, y las que pasen de MaxImagesPerComment, pierden el identificador: ninguno ajeno sobrevive. lost son esas.
func RewriteImageRefs(body string, to func(uuid.UUID) (uuid.UUID, bool)) (out string, lost int) {
	named := map[uuid.UUID]bool{}
	out = looseImageRef.ReplaceAllStringFunc(body, func(ref string) string {
		id, err := uuid.Parse(looseImageRef.FindStringSubmatch(ref)[1])
		if err == nil {
			if here, ok := to(id); ok && (named[here] || len(named) < MaxImagesPerComment) {
				named[here] = true
				return "imagen/" + here.String()
			}
		}
		lost++
		return lostImage
	})
	return out, lost
}

// attachImages publica, en la transacción que guarda c, las subidas de actor que body nombra. Las de otra persona o de otro
// proyecto se quedan como estaban: quien lea el comentario no las ve.
func attachImages(ctx context.Context, q *store.Queries, sub Subject, c store.ConvComment, actor Actor, body string) error {
	if sub.Kind != issueSubject {
		return nil
	}
	ids := imageRefs(body)
	if len(ids) > MaxImagesPerComment {
		return ErrImages
	}
	if len(ids) == 0 || actor.UserID == nil {
		return nil
	}
	return q.AttachIssueImages(ctx, store.AttachIssueImagesParams{CommentID: c.ID, ProjectID: sub.Project.ID, Ids: ids, UploaderID: *actor.UserID})
}

// AddIssueImage guarda sin publicar una imagen ya recodificada (gallery.PreparePicture). q es la transacción que aparta el
// espacio de quien la sube.
func AddIssueImage(ctx context.Context, q store.Querier, project, uploader uuid.UUID, mime string, data []byte) (uuid.UUID, error) {
	id, err := q.InsertIssueImage(ctx, store.InsertIssueImageParams{ProjectID: project, UploaderID: uploader, Mime: mime, Data: data, MaxHour: MaxImagesPerHour})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrImageRate
	}
	return id, err
}

// IssueImage son los bytes de una imagen para v, que ya puede ver el proyecto (lo comprueba quien llama). La ve quien puede
// leer el texto del comentario que la publicó (ReadsText); si ya no está en el texto y solo queda en el historial, quien
// puede leer las versiones; sin publicar, solo quien la subió. Para los demás no existe.
func (s *Service) IssueImage(ctx context.Context, project, id uuid.UUID, v Viewer) (mime string, data []byte, err error) {
	img, err := s.asset(ctx, project, id, v)
	if err != nil {
		return "", nil, err
	}
	if img.FileName != nil { // un archivo nunca se entrega como imagen (archivos.go)
		return "", nil, ErrNotFound
	}
	return img.Mime, img.Data, nil
}

// asset es la fila de una imagen o de un archivo, si v la puede ver.
func (s *Service) asset(ctx context.Context, project, id uuid.UUID, v Viewer) (none store.GetIssueImageRow, err error) {
	img, err := s.q.GetIssueImage(ctx, store.GetIssueImageParams{ProjectID: project, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, ErrNotFound
	}
	if err != nil {
		return none, err
	}
	if img.CommentID == nil {
		if v.SinIssues || v.UserID == nil || *v.UserID != img.UploaderID {
			return none, ErrNotFound
		}
		return img, nil
	}
	c, err := s.Comment(ctx, *img.CommentID)
	if err != nil {
		return none, err
	}
	// Los de un cambio y los de una discusión son los que copia una migración (internal/migrate); cada uno se va con su sección.
	if c.ProjectID != project || c.PurgedAt.Valid {
		return none, ErrNotFound
	}
	switch c.SubjectKind {
	case landSubject:
	case issueSubject:
		if v.SinIssues {
			return none, ErrNotFound
		}
	case discussionSubject:
		if err := s.readsDiscussion(ctx, project, c.SubjectKey, v); err != nil {
			return none, err
		}
	default:
		return none, ErrNotFound
	}
	hidden, err := s.IsHidden(ctx, c.ID)
	if err != nil {
		return none, err
	}
	if !ReadsText(c, hidden, v) {
		return none, ErrNotFound
	}
	if !strings.Contains(c.Body, IssueImagePath(id)) && !strings.Contains(c.Body, IssueFilePath(id)) {
		writer := c.AuthorID
		if c.Role == "description" {
			if by := s.creator(ctx, project, c.SubjectKind, c.SubjectKey); by != nil {
				writer = by
			}
		}
		if !ReadsVersions(c, hidden, v, writer) && !s.readsAsResponsible(ctx, c, hidden, v, writer) {
			return none, ErrNotFound
		}
	}
	return img, nil
}

// readsDiscussion da ErrNotFound si de la discusión number no se entrega nada: no está, la sección está apagada o está oculta
// y quien mira no modera.
func (s *Service) readsDiscussion(ctx context.Context, project uuid.UUID, number string, v Viewer) error {
	n, err := strconv.ParseInt(number, 10, 32)
	if err != nil {
		return ErrNotFound
	}
	p, err := s.q.ProjectByID(ctx, project)
	if err != nil {
		return err
	}
	d, err := s.q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: project, Number: int32(n)})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if !p.DiscussionsOn || d.Hidden && !v.Moderator {
		return ErrNotFound
	}
	return nil
}

// DropImages borra para siempre las imágenes de un comentario: lo usa quien modera (la capa web comprueba que lo sea). Cada
// una queda en la lista de lo eliminado, para que un respaldo anterior no la devuelva.
func (s *Service) DropImages(ctx context.Context, project, comment uuid.UUID) (n int, err error) {
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		ids, err := q.ModerateCommentImages(ctx, store.ModerateCommentImagesParams{ProjectID: project, CommentID: comment})
		if err != nil {
			return err
		}
		gone := make([]purgados.Entry, len(ids))
		for i, id := range ids {
			gone[i] = purgados.NewRow(purgados.Image, project, id)
		}
		n = len(ids)
		return s.Purged.Record(ctx, q, gone...) // lo último antes de confirmar
	})
	return n, err
}
