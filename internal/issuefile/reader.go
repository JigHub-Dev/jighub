package issuefile

// Leer un archivo que llega de fuera. Se da por hostil: nada se carga entero, todo tiene tope y lo que no sea exactamente el
// formato se rechaza.

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// ErrInvalid es que el archivo no es una exportación que se pueda importar.
var ErrInvalid = idioma.NuevoError(textos.IssuesIArchNoExportacion)

type invalid struct {
	what string                       // en español, que es lo que se guarda
	say  func(context.Context) string // en la lengua de quien mira; nil: solo hay what
}

func (e *invalid) Error() string { return textos.IssuesIArchNoVale.T(inSpanish(), e.what) }
func (e *invalid) Unwrap() error { return ErrInvalid }

// Mensaje es el rechazo en la lengua de quien mira.
func (e *invalid) Mensaje(ctx context.Context) string {
	what := e.what
	if e.say != nil {
		what = e.say(ctx)
	}
	return textos.IssuesIArchNoVale.T(ctx, what)
}

func inSpanish() context.Context { return idioma.Con(context.Background(), "es") }

// Invalid es el rechazo de un archivo, con por qué.
func Invalid(format string, a ...any) error { return &invalid{what: fmt.Sprintf(format, a...)} }

func rejected(say func(context.Context) string) error { return &invalid{say(inSpanish()), say} }

// names son los archivos que lleva una exportación: todos y solo estos.
var names = []string{ManifestName, LabelsName, MilestonesName, IssuesName, CommentsName, EventsName, ChangesName}

const (
	endLen = 22 // el registro del final de un zip sin comentario
	// maxDirectory es lo más que ocupa el índice de un zip de siete archivos, con mucho margen; cada imagen suma imageRecord.
	maxDirectory = 32 << 10
	imageRecord  = 192
	fileRecord   = imageRecord + maxNameBytes // un adjunto lleva además su nombre
	// Con 0xFFFF registros o bytes de índice archive/zip busca un registro zip64, que cambiaría lo que checkEnd acaba de mirar.
	zip64Mark = 0xFFFF
)

// Archive es un archivo abierto y ya mirado por fuera.
type Archive struct {
	files  map[string]*zip.File
	images []ImageRef
	docs   []FileRef
	max    Limits
}

// FileRef es un adjunto del archivo: como ImageRef, y el nombre de descarga tal como venga (quien lo guarde lo limpia).
type FileRef struct {
	Comment string
	ID      uuid.UUID
	Name    string
	file    *zip.File
}

// Files son los adjuntos que lleva, en el orden del zip.
func (a *Archive) Files() []FileRef { return a.docs }

// ReadFile son los bytes de ref, con el tope de un adjunto.
func (a *Archive) ReadFile(ref FileRef) ([]byte, error) {
	rc, err := ref.file.Open()
	if err != nil {
		return nil, rejected(textos.IssuesIArchAbrirAdjunto.T)
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, a.max.FileBytes+1))
	if err != nil {
		return nil, rejected(textos.IssuesIArchAdjuntoDanado.T)
	}
	if int64(len(b)) > a.max.FileBytes {
		return nil, rejected(func(ctx context.Context) string {
			return textos.IssuesIArchAdjuntoGrande.T(ctx, int64(a.max.FileBytes>>20))
		})
	}
	return b, nil
}

// ImageRef es una imagen del archivo: su identificador en el origen y el del comentario que la publicó.
type ImageRef struct {
	Comment string
	ID      uuid.UUID
	file    *zip.File
}

// Images son las imágenes que lleva, en el orden del zip.
func (a *Archive) Images() []ImageRef { return a.images }

// ReadImage son los bytes de ref, con el tope de una imagen. No dicen que sea una imagen: quien la guarde la recodifica.
func (a *Archive) ReadImage(ref ImageRef) ([]byte, error) {
	rc, err := ref.file.Open()
	if err != nil {
		return nil, rejected(textos.IssuesIArchAbrirImagen.T)
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, a.max.ImageBytes+1))
	if err != nil {
		return nil, rejected(textos.IssuesIArchImagenDanada.T)
	}
	if int64(len(b)) > a.max.ImageBytes {
		return nil, rejected(func(ctx context.Context) string {
			return textos.IssuesIArchImagenGrande.T(ctx, int64(a.max.ImageBytes>>20))
		})
	}
	return b, nil
}

// reImage es el nombre de la entrada de una imagen: solo identificadores, nada que sirva de ruta.
var reImage = regexp.MustCompile(`^` + ImagesDir + `([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})_([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

// reFile es el de un adjunto, con la misma forma.
var reFile = regexp.MustCompile(`^` + FilesDir + `([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})_([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

// checkEnd mira el final del zip antes de dárselo a archive/zip, que carga el índice entero en memoria: aquí se acota cuánto
// índice puede haber. No se admiten comentarios, datos delante ni zip64, que una exportación no lleva.
func checkEnd(r io.ReaderAt, size int64, images, files int) error {
	if size < endLen {
		return rejected(textos.IssuesIArchNoZip.T)
	}
	var end [endLen]byte
	if _, err := r.ReadAt(end[:], size-endLen); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	le := binary.LittleEndian
	if string(end[:4]) != "PK\x05\x06" || le.Uint16(end[20:]) != 0 {
		return rejected(textos.IssuesIArchZipCola.T)
	}
	records, dirSize, dirAt := int(le.Uint16(end[10:])), int64(le.Uint32(end[12:])), int64(le.Uint32(end[16:]))
	extra := records - len(names)
	if extra < 0 || extra > images+files || records == zip64Mark || dirSize == zip64Mark ||
		dirSize > maxDirectory+int64(min(extra, images))*imageRecord+int64(min(extra, files))*fileRecord || dirAt+dirSize != size-endLen {
		return rejected(textos.IssuesIArchIndice.T)
	}
	return nil
}

// Open abre el archivo de size bytes.
func Open(r io.ReaderAt, size int64, max Limits) (*Archive, error) {
	if size > max.ArchiveBytes {
		return nil, rejected(func(ctx context.Context) string { return textos.IssuesIArchPasa.T(ctx, int64(max.ArchiveBytes>>20)) })
	}
	if err := checkEnd(r, size, max.Images, max.Files); err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		// Un nombre con rutas peligrosas también llega aquí (zip.ErrInsecurePath): no se usa ninguno como ruta.
		return nil, rejected(textos.IssuesIArchZipDanado.T)
	}
	a := &Archive{files: map[string]*zip.File{}, max: max}
	var total, pictures, attached uint64
	seen := map[uuid.UUID]bool{}
	for _, f := range zr.File {
		image, doc := reImage.FindStringSubmatch(f.Name), reFile.FindStringSubmatch(f.Name)
		if image == nil && doc == nil && (!slices.Contains(names, f.Name) || a.files[f.Name] != nil) {
			return nil, rejected(textos.IssuesIArchSobran.T)
		}
		if (f.Method != zip.Deflate && f.Method != zip.Store) || f.Flags&1 != 0 {
			return nil, rejected(textos.IssuesIArchCompresion.T)
		}
		if f.UncompressedSize64 > uint64(max.TotalBytes) {
			return nil, rejected(func(ctx context.Context) string {
				return textos.IssuesIArchDescomprimido.T(ctx, int64(max.TotalBytes>>20))
			})
		}
		if total += f.UncompressedSize64; total > uint64(max.TotalBytes) {
			return nil, rejected(func(ctx context.Context) string {
				return textos.IssuesIArchDescomprimido.T(ctx, int64(max.TotalBytes>>20))
			})
		}
		if doc != nil {
			id, err := uuid.Parse(doc[2])
			if err != nil || seen[id] {
				return nil, rejected(textos.IssuesIArchAdjuntoRepetido.T)
			}
			seen[id] = true
			if len(f.Comment) > maxNameBytes {
				return nil, rejected(textos.IssuesIArchNombreLargo.T)
			}
			if f.UncompressedSize64 > uint64(max.FileBytes) {
				return nil, rejected(func(ctx context.Context) string {
					return textos.IssuesIArchAdjuntoGrande.T(ctx, int64(max.FileBytes>>20))
				})
			}
			if attached += f.UncompressedSize64; attached > uint64(max.FilesBytes) {
				return nil, rejected(func(ctx context.Context) string {
					return textos.IssuesIArchAdjuntosGrandes.T(ctx, int64(max.FilesBytes>>20))
				})
			}
			if a.docs = append(a.docs, FileRef{Comment: doc[1], ID: id, Name: f.Comment, file: f}); len(a.docs) > max.Files {
				return nil, rejected(func(ctx context.Context) string { return textos.IssuesIArchMuchosAdjuntos.T(ctx, int64(max.Files)) })
			}
			continue
		}
		if image == nil {
			a.files[f.Name] = f
			continue
		}
		id, err := uuid.Parse(image[2])
		if err != nil || seen[id] {
			return nil, rejected(textos.IssuesIArchImagenRepetida.T)
		}
		seen[id] = true
		if f.UncompressedSize64 > uint64(max.ImageBytes) {
			return nil, rejected(func(ctx context.Context) string {
				return textos.IssuesIArchImagenGrande.T(ctx, int64(max.ImageBytes>>20))
			})
		}
		if pictures += f.UncompressedSize64; pictures > uint64(max.ImagesBytes) {
			return nil, rejected(func(ctx context.Context) string {
				return textos.IssuesIArchImagenesGrandes.T(ctx, int64(max.ImagesBytes>>20))
			})
		}
		if a.images = append(a.images, ImageRef{Comment: image[1], ID: id, file: f}); len(a.images) > max.Images {
			return nil, rejected(func(ctx context.Context) string { return textos.IssuesIArchMuchasImagenes.T(ctx, int64(max.Images)) })
		}
	}
	if len(a.files) != len(names) {
		return nil, rejected(textos.IssuesIArchFaltan.T)
	}
	return a, nil
}

// counted corta lo que descomprime más de lo que declaró.
type counted struct {
	r    io.Reader
	left int64
}

func (c *counted) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if c.left -= int64(n); c.left < 0 {
		return 0, rejected(textos.IssuesIArchMasDeclarado.T)
	}
	return n, err
}

func (a *Archive) open(name string) (io.Reader, io.Closer, error) {
	f := a.files[name]
	rc, err := f.Open()
	if err != nil {
		return nil, nil, rejected(func(ctx context.Context) string { return textos.IssuesIArchNoAbrir.T(ctx, name) })
	}
	return &counted{r: rc, left: int64(f.UncompressedSize64)}, rc, nil
}

// decode lee exactamente un valor JSON de b, sin campos desconocidos ni nada detrás.
func decode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errors.New("sobra texto")
	}
	return nil
}

// Manifest lee el manifiesto y comprueba que es de un formato que se conoce.
func (a *Archive) Manifest() (Manifest, error) {
	var m Manifest
	r, c, err := a.open(ManifestName)
	if err != nil {
		return m, err
	}
	defer c.Close()
	b, err := io.ReadAll(io.LimitReader(r, int64(a.max.ManifestBytes)+1))
	if err != nil {
		return m, rejected(textos.IssuesIArchManifiestoIlegible.T)
	}
	if len(b) > a.max.ManifestBytes {
		return m, rejected(textos.IssuesIArchManifiestoGrande.T)
	}
	var head struct {
		Format  string `json:"formato"`
		Version int    `json:"version"`
	}
	if json.Unmarshal(b, &head) != nil || head.Format != Format {
		return m, rejected(textos.IssuesIArchNoJighub.T)
	}
	if head.Version != Version {
		return m, rejected(func(ctx context.Context) string { return textos.IssuesIArchVersion.T(ctx, head.Version, Version) })
	}
	if err := decode(b, &m); err != nil {
		return m, rejected(textos.IssuesIArchManifiestoMal.T)
	}
	return m, nil
}

// Each llama a f con cada línea del archivo name, de una en una; como mucho limit.
func Each[T any](a *Archive, name string, limit int, f func(T) error) error {
	r, c, err := a.open(name)
	if err != nil {
		return err
	}
	defer c.Close()
	br := bufio.NewReaderSize(r, a.max.LineBytes)
	for n := 1; ; n++ {
		line, err := br.ReadSlice('\n')
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			return rejected(func(ctx context.Context) string { return textos.IssuesIArchLineaLarga.T(ctx, name, n) })
		case errors.Is(err, io.EOF) && len(line) == 0:
			return nil
		case errors.Is(err, ErrInvalid):
			return err
		case err != nil && !errors.Is(err, io.EOF):
			return rejected(func(ctx context.Context) string { return textos.IssuesIArchDanado.T(ctx, name) })
		}
		if n > limit {
			return rejected(func(ctx context.Context) string { return textos.IssuesIArchMuchasLineas.T(ctx, name, limit) })
		}
		var v T
		if err := decode(line, &v); err != nil {
			return rejected(func(ctx context.Context) string { return textos.IssuesIArchLineaMal.T(ctx, name, n) })
		}
		if err := f(v); err != nil {
			return err
		}
	}
}
