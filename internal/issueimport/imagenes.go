package issueimport

// Las imágenes y los adjuntos subidos en el origen se copian a los del issue, para que no dependan de que el origen siga en
// pie. Se piden por el cliente del origen (netguard), solo los que sus textos enlazan y son archivos subidos allí: de GitLab
// y Gitea, del mismo proyecto o instalación y con el token; de GitHub, sin credencial (imagenes_github.go). Lo que no se
// pueda traer sigue apuntando al origen (copiar.go).

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/textos"
)

const (
	// maxPictureDownload es lo más que se lee de una imagen (el mismo tope que el de subirla a mano).
	maxPictureDownload = 4 << 20
	// maxRunPictures y maxRunPictureBytes acotan lo que copia una importación.
	maxRunPictures     = 2000
	maxRunPictureBytes = 512 << 20
	maxPictureFails    = 5 // seguidas
)

var (
	// ErrPicture: eso no es una imagen que se pueda guardar.
	ErrPicture = errors.New("no es una imagen que se pueda guardar")
	// ErrPictureRoom: no queda espacio; no se piden más.
	ErrPictureRoom = errors.New("no queda espacio para más imágenes")
)

// ImportedText es un texto importado de un issue (la descripción o un comentario).
type ImportedText struct {
	ID   uuid.UUID
	Body string
}

// PictureStore guarda las imágenes de lo importado. La pone la web, que sabe de espacio y de recodificar.
type PictureStore interface {
	ImportedTexts(ctx context.Context, p conv.Project, number int) ([]ImportedText, error)
	// AddPicture guarda data como imagen de ese texto, a cuenta de uploader, y devuelve cómo nombrarla en él.
	AddPicture(ctx context.Context, p conv.Project, comment, uploader uuid.UUID, data []byte) (string, error)
	// SetImportedText cambia el texto si sigue siendo old.
	SetImportedText(ctx context.Context, comment uuid.UUID, old, body string) error
}

// uploader lo cumple el Provider cuyas imágenes se pueden pedir.
type uploader interface {
	// upload dice con qué pedir ese enlace, si es un archivo subido al origen.
	upload(link string) (string, bool)
	picture(ctx context.Context, id string, save func(io.Reader) error) error
}

// issuePictures lo cumple el que necesita saber de qué issue del origen son las imágenes que se le van a pedir.
type issuePictures interface{ picturesOf(number int) }

func (g *GitLab) picture(ctx context.Context, id string, save func(io.Reader) error) error {
	return g.Attachment(ctx, id, save)
}

func (g *Gitea) picture(ctx context.Context, id string, save func(io.Reader) error) error {
	return g.Attachment(ctx, id, save)
}

func (g *GitLab) upload(link string) (string, bool) {
	return g.project.Upload(link, g.projectID.Load())
}

func (g *Gitea) upload(link string) (string, bool) {
	id, ok := strings.CutPrefix(link, g.project.Server+"/attachments/")
	if !ok || !gtUUIDRE.MatchString(id) {
		return "", false
	}
	return id, true
}

// FileStore lo cumple el PictureStore que además guarda archivos que no son imágenes (copiar.go). Sin él, solo se copian
// las imágenes.
type FileStore interface {
	// AddFile guarda data como archivo de ese texto, a cuenta de uploader, y devuelve cómo nombrarlo en él.
	AddFile(ctx context.Context, p conv.Project, comment, uploader uuid.UUID, name string, data []byte) (string, error)
}

// attachedHeading encabeza los adjuntos que el texto de Gitea no nombraba (enlaces.go).
const attachedHeading = "**Adjuntos en el origen**\n"

// bringPictures copia las imágenes y los adjuntos de los textos importados del issue number. Ningún fallo tumba la
// importación: lo que no se trae se cuenta y queda como enlace al origen.
func (m *Manager) bringPictures(ctx context.Context, x *run, prov Provider, p conv.Project, number, origin int) {
	m.bringTexts(ctx, x, prov, origin, func() ([]ImportedText, error) { return m.Pictures.ImportedTexts(ctx, p, number) }, p)
}

// bringTexts es bringPictures con los textos que da load.
func (m *Manager) bringTexts(ctx context.Context, x *run, prov Provider, origin int, load func() ([]ImportedText, error), p conv.Project) {
	src, ok := prov.(uploader)
	if !ok || m.Pictures == nil || x.snap().ByID == uuid.Nil {
		return
	}
	if of, ok := prov.(issuePictures); ok {
		of.picturesOf(origin)
	}
	texts, err := load()
	if err != nil {
		x.pics.left++
		return
	}
	for _, t := range texts {
		m.textPictures(ctx, x, src, p, t)
	}
}

func (m *Manager) textPictures(ctx context.Context, x *run, src uploader, p conv.Project, t ImportedText) {
	got, saved := CopyText(ctx, m.Pictures, src, &x.pics, p, t, x.snap().ByID, "")
	x.keepLeft(got.Left)
	if !saved {
		x.pics.left += got.Pictures
		x.pics.filesLeft += got.Files
		return
	}
	x.update(func(r *Run) { r.Pictures, r.Files = r.Pictures+got.Pictures, r.Files+got.Files })
}

// CopyText copia los archivos que enlaza un texto importado y lo guarda apuntando aquí. prefix va delante de las rutas
// cuando el texto no se lee en la página de un issue. saved es false si había algo que escribir y el texto no se guardó.
func CopyText(ctx context.Context, store PictureStore, src AssetClient, t *Tally, p conv.Project, text ImportedText, by uuid.UUID, prefix string) (got Copied, saved bool) {
	sink := Sink{
		Picture: func(ctx context.Context, data []byte) (string, error) {
			path, err := store.AddPicture(ctx, p, text.ID, by, data)
			return prefix + path, err
		},
		Room: conv.MaxImagesPerComment - len(conv.ImageRefs(text.Body)),
	}
	if files, ok := store.(FileStore); ok {
		sink.File = func(ctx context.Context, name string, data []byte) (string, error) {
			path, err := files.AddFile(ctx, p, text.ID, by, name, data)
			return prefix + path, err
		}
	}
	body, got := CopyAssets(ctx, src, t, sink, text.Body)
	if got.Pictures+got.Files == 0 {
		return got, true
	}
	if len(got.Left) == 0 {
		body = strings.Replace(body, attachedHeading, "**Adjuntos**\n", 1)
	}
	// Lo ya copiado se enlaza aunque se haya cancelado: si no, la siguiente lo copiaría otra vez.
	return got, store.SetImportedText(context.WithoutCancel(ctx), text.ID, text.Body, body) == nil
}

// PicturesOf le dice al cliente de qué issue o pull request del origen son los archivos que se le van a pedir: GitHub lo
// necesita para las imágenes de un repositorio privado.
func PicturesOf(client AssetClient, number int) {
	if of, ok := client.(issuePictures); ok {
		of.picturesOf(number)
	}
}

func (x *run) keepLeft(left []Left) {
	if len(left) == 0 {
		return
	}
	x.update(func(r *Run) { r.Left = append(r.Left, left[:min(len(left), maxLeft-len(r.Left))]...) })
}

// pictureOmissions dice en el resumen lo que no se copió.
func (x *run) pictureOmissions() {
	s := x.pics
	noRoom := s.noRoom
	why := func(ctx context.Context) string {
		if noRoom {
			return textos.IssuesIImpSinEspacio.T(ctx)
		}
		return ""
	}
	if s.left > 0 {
		n := s.left
		x.omitSaid(func(ctx context.Context) string { return textos.IssuesIImpImagenesNo.T(ctx, n, why(ctx)) })
	}
	if s.filesLeft > 0 {
		n := s.filesLeft
		x.omitSaid(func(ctx context.Context) string { return textos.IssuesIImpArchivosNo.T(ctx, n, why(ctx)) })
	}
}
