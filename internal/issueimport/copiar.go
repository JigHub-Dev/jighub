package issueimport

// Copiar lo que un texto en markdown enlaza y es un archivo subido al origen. Lo usan los issues (imagenes.go) y, desde
// internal/migrate, los pull requests, las notas de versiones y la wiki: cada uno dice dónde se guarda (Sink) y aquí se
// decide qué se pide, con qué topes y cómo queda escrito. Solo se pide lo que el cliente del origen reconoce como suyo
// (uploader), así que un texto ajeno no consigue que jighub llame a otra máquina.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/conv"
)

const (
	// maxFileDownload es lo más que ocupa un adjunto que no es imagen.
	maxFileDownload = 25 << 20
	// maxRunFiles y maxRunFileBytes acotan los archivos que copia una importación; maxTextFiles, los de un texto.
	maxRunFiles     = 1000
	maxRunFileBytes = 1 << 30
	maxTextFiles    = 30
	// maxLeft es cuántos de los que no se copiaron se guardan con su porqué.
	maxLeft = 500
)

// AttachmentError es un fallo al guardar un adjunto con un texto para la persona.
func AttachmentError(msg string) error { return attachmentErr(msg) }

// AssetClient es el cliente de un origen cuyos archivos subidos se pueden pedir (GitHub, GitLab, Gitea y Forgejo).
type AssetClient = uploader

// Sink es dónde se guarda lo traído de un texto. Cada función devuelve cómo escribir en él lo guardado.
type Sink struct {
	// Picture guarda una imagen; ErrPicture: no lo es. nil: ahí no se guardan imágenes.
	Picture func(ctx context.Context, data []byte) (string, error)
	// File guarda cualquier otro archivo. nil: ahí solo se guardan imágenes.
	File func(ctx context.Context, name string, data []byte) (string, error)
	// Room es cuántas imágenes más admite el texto; negativo, las que sean.
	Room int
}

// Left es un enlace a un archivo del origen que no se copió, y por qué.
type Left struct{ Link, Why string }

// Copied es lo que pasó con un texto.
type Copied struct {
	Pictures, Files int
	Left            []Left
}

// Tally es lo que lleva copiado una importación; solo lo toca la goroutine que importa.
type Tally struct {
	done, bytes      int
	files, fileBytes int
	fails, fileFails int
	left             int // imágenes que no se copiaron
	filesLeft        int
	stop, stopFiles  bool
	noRoom           bool
}

type linkKind int

const (
	linkBare      linkKind = iota // suelta en el texto
	linkAngle                     // <https://…>
	linkImage                     // ![texto](…)
	linkHTMLImage                 // <img src="…">
	linkDest                      // [texto](…), [ref]: … o un atributo de una etiqueta
)

// textLink es una dirección http(s) de un texto y cómo está escrita.
type textLink struct {
	url        string
	start, end int
	kind       linkKind
	bang       int    // en linkImage, dónde está su «!»
	label      string // el texto del enlace o de la imagen
}

var (
	// Una dirección, con los paréntesis que vayan en pareja («captura(1).zip»).
	textLinkRE = regexp.MustCompile("https?://[^\\s<>\"'`()\\[\\]]+(?:\\([^\\s<>\"'`()\\[\\]]*\\)[^\\s<>\"'`()\\[\\]]*)*")
	imageAtRE  = regexp.MustCompile(`!\[([^\]\n]*)\]\(<?$`)
	linkAtRE   = regexp.MustCompile(`\[([^\]\n]*)\]\(<?$`)
	imgSrcRE   = regexp.MustCompile(`(?i)<img\b[^>\n]*?\bsrc=["']$`)
	otherAtRE  = regexp.MustCompile(`(?:\]\(<?|=["']|(?:^|\n) {0,3}\[[^\]\n]+\]:[ \t]*<?)$`)
	fenceRE    = regexp.MustCompile("(?m)^ {0,3}(?:```|~~~)")
)

// Links son las direcciones de body, en orden y sin repetir; lo escrito como código no cuenta.
func Links(body string) []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range textLinks(body) {
		if !seen[l.url] {
			seen[l.url] = true
			out = append(out, l.url)
		}
	}
	return out
}

// textLinks son las direcciones de body, en orden. Lo que va pegado a una comilla invertida es código y no se cuenta, ni las
// sueltas dentro de un bloque de código.
func textLinks(body string) []textLink {
	var out []textLink
	for _, at := range textLinkRE.FindAllStringIndex(body, -1) {
		l := textLink{start: at[0], end: at[1]}
		from := max(0, l.start-600)
		before := body[from:l.start]
		switch {
		case strings.HasSuffix(before, "`"):
			continue
		case imageAtRE.MatchString(before):
			m := imageAtRE.FindStringSubmatchIndex(before)
			l.kind, l.bang, l.label = linkImage, from+m[0], before[m[2]:m[3]]
		case linkAtRE.MatchString(before):
			m := linkAtRE.FindStringSubmatch(before)
			l.kind, l.label = linkDest, m[1]
		case imgSrcRE.MatchString(before):
			l.kind = linkHTMLImage
		case otherAtRE.MatchString(before):
			l.kind = linkDest
		default:
			l.end = l.start + len(strings.TrimRight(body[l.start:l.end], ".,;:!?*_~"))
			if len(fenceRE.FindAllStringIndex(body[:l.start], -1))%2 == 1 {
				continue
			}
			if strings.HasSuffix(before, "<") && strings.HasPrefix(body[l.end:], ">") {
				l.kind = linkAngle
			}
		}
		l.url = body[l.start:l.end]
		out = append(out, l)
	}
	return out
}

// wanted es un archivo del origen que un texto enlaza, con todas las formas en que lo hace.
type wanted struct {
	link, id, label  string
	image, onlyImage bool // alguna aparición lo enseña como imagen; todas son <img>
	asTag            bool // solo sale en <img>: si no cabe como imagen, la etiqueta se cambia por un enlace de descarga
	inHTML           bool // alguna <img> está donde un enlace de markdown no se leería
	path, name       string
	picture          bool
}

// CopyAssets copia lo que body enlaza y es del origen, y devuelve el texto apuntando aquí. Ningún fallo se devuelve como
// error: lo que no se puede traer queda como estaba y en Left, con su porqué.
func CopyAssets(ctx context.Context, src AssetClient, t *Tally, s Sink, body string) (string, Copied) {
	var out Copied
	links := textLinks(body)
	var order []*wanted
	byLink := map[string]*wanted{}
	for _, l := range links {
		id, ok := src.upload(l.url)
		if !ok {
			continue
		}
		w := byLink[l.url]
		if w == nil {
			w = &wanted{link: l.url, id: id, onlyImage: true}
			byLink[l.url], order = w, append(order, w)
		}
		w.image = w.image || l.kind == linkImage || l.kind == linkHTMLImage
		w.inHTML = w.inHTML || l.kind == linkHTMLImage && inHTMLBlock(body, l.start)
		w.onlyImage = w.onlyImage && l.kind == linkHTMLImage
		if w.label == "" && l.kind == linkDest {
			w.label = l.label
		}
	}
	files := 0
	for _, w := range order {
		// Una <img> solo se cambia por un enlace de descarga cuando es una imagen demasiado grande para verse aquí: si no, o
		// si va dentro de un bloque de HTML, queda como está.
		canFile := s.File != nil && !w.onlyImage
		canPicture := s.Picture != nil && w.image
		w.asTag = s.File != nil && w.onlyImage && !w.inHTML && canPicture
		if !canPicture && !canFile {
			continue
		}
		why := t.bring(ctx, src, s, w, canPicture, canFile && files < maxTextFiles, out.Pictures)
		if why != "" {
			if len(out.Left) < maxLeft {
				out.Left = append(out.Left, Left{Link: w.link, Why: why})
			}
			if w.image {
				t.left++
			} else {
				t.filesLeft++
			}
			continue
		}
		if w.picture {
			out.Pictures++
		} else {
			files++
			out.Files++
		}
	}
	return rewriteLinks(body, links, byLink, s.File != nil), out
}

// inHTMLBlock dice si lo que hay en la posición at puede ir dentro de un bloque de HTML: en su párrafo ya se había abierto
// otra etiqueta.
func inHTMLBlock(body string, at int) bool {
	before := body[:at]
	before = before[max(0, strings.LastIndex(before, "<")):] // la de la propia <img>
	paragraph := body[:at-len(before)]
	if n := strings.LastIndex(paragraph, "\n\n"); n >= 0 {
		paragraph = paragraph[n:]
	}
	return strings.Contains(paragraph, "<")
}

// bring pide w y lo guarda; why, si no vacío, es por qué no entró.
func (t *Tally) bring(ctx context.Context, src AssetClient, s Sink, w *wanted, canPicture, canFile bool, pictures int) (why string) {
	full := canPicture && (t.stop || t.done >= maxRunPictures || t.bytes >= maxRunPictureBytes || s.Room >= 0 && pictures >= s.Room)
	switch {
	case t.stop:
		return "no se llegó a pedir: la importación dejó de traer adjuntos (mira los avisos anteriores)"
	case full && !canFile:
		if s.Room >= 0 && pictures >= s.Room {
			return "un texto admite como mucho " + strconv.Itoa(conv.MaxImagesPerComment) + " imágenes"
		}
		return "se llegó al tope de imágenes de una importación"
	case full:
		canPicture = false
	}
	if !canPicture {
		switch {
		case !canFile:
			return "un texto admite como mucho " + strconv.Itoa(maxTextFiles) + " archivos"
		case t.stopFiles:
			return "no se llegó a pedir: fallaron varios archivos seguidos"
		case t.files >= maxRunFiles || t.fileBytes >= maxRunFileBytes:
			return "se llegó al tope de archivos de una importación (" + strconv.Itoa(maxRunFiles) + " o " + strconv.Itoa(maxRunFileBytes>>30) + " GiB)"
		}
	}
	limit := int64(maxPictureDownload)
	if canFile || w.asTag && canPicture {
		limit = maxFileDownload
	}
	var data []byte
	err := src.picture(ctx, w.id, func(r io.Reader) (err error) {
		data, err = io.ReadAll(io.LimitReader(r, limit+1))
		return err
	})
	if err != nil {
		return t.failed(ctx, err, !w.image)
	}
	if int64(len(data)) > limit {
		return "pasa el tope de " + strconv.Itoa(int(limit>>20)) + " MB por " + map[bool]string{true: "archivo", false: "imagen"}[canFile]
	}
	w.name = assetName(w, data)
	if answeredWithPage(data, w.name) {
		return "el origen contestó con una página (¿pide iniciar sesión?) y no con el archivo"
	}
	if canPicture && len(data) <= maxPictureDownload {
		path, err := s.Picture(ctx, data)
		switch {
		case err == nil:
			w.path, w.picture = path, true
			t.fails, t.done, t.bytes = 0, t.done+1, t.bytes+len(data)
			return ""
		case !errors.Is(err, ErrPicture):
			return t.failed(ctx, err, false)
		}
	}
	big := w.asTag && len(data) > maxPictureDownload && strings.HasPrefix(http.DetectContentType(data), "image/")
	switch {
	case !canFile && !big:
		return "no es una imagen que se pueda guardar (tipo no admitido o más de 4 MB)"
	case len(data) == 0:
		return "llegó vacío"
	case t.files >= maxRunFiles || t.fileBytes+len(data) > maxRunFileBytes:
		return "se llegó al tope de archivos de una importación (" + strconv.Itoa(maxRunFiles) + " o " + strconv.Itoa(maxRunFileBytes>>30) + " GiB)"
	}
	path, err := s.File(ctx, w.name, data)
	if err != nil {
		return t.failed(ctx, err, true)
	}
	w.path = path
	t.fileFails, t.files, t.fileBytes = 0, t.files+1, t.fileBytes+len(data)
	return ""
}

// failed dice por qué no entró y, si no tiene sentido seguir pidiendo, lo para.
func (t *Tally) failed(ctx context.Context, err error, file bool) string {
	var rl *RateLimitError
	switch {
	case errors.Is(err, ErrPictureRoom):
		t.noRoom, t.stop = true, true
		return "no queda espacio: libera sitio en Ajustes → Tu trabajo → Espacio"
	case errors.As(err, &rl):
		t.stop = true
		return "el origen pidió esperar por su límite de peticiones"
	case errors.Is(err, ErrBudget), ctx.Err() != nil:
		t.stop = true
		return "se llegó al tope de lo que descarga una importación"
	case errors.Is(err, ErrPicture):
		return "no es una imagen que se pueda guardar"
	}
	if file {
		t.fileFails++
		t.stopFiles = t.stopFiles || t.fileFails >= maxPictureFails
	} else if t.fails++; t.fails >= maxPictureFails {
		t.stop = true
	}
	return oneLine(Reason(err))
}

// answeredWithPage reconoce la página de entrada o de error que algunos orígenes dan en lugar del archivo.
func answeredWithPage(data []byte, name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".html", ".htm", ".xhtml":
		return false
	}
	return strings.HasPrefix(http.DetectContentType(data), "text/html")
}

var sniffedExt = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "video/mp4": ".mp4",
	"video/webm": ".webm", "application/pdf": ".pdf", "application/zip": ".zip", "application/x-gzip": ".gz",
}

var extensionRE = regexp.MustCompile(`\.[A-Za-z][A-Za-z0-9]{0,7}$`)

var opaqueNameRE = regexp.MustCompile(`^(?:[0-9]+|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

// assetName es el nombre con que se descarga: el que le puso el texto si parece un nombre de archivo, o el de su dirección.
func assetName(w *wanted, data []byte) string {
	name := ""
	if extensionRE.MatchString(w.label) {
		name = conv.FileName(w.label)
	}
	if name == "" {
		if u, err := url.Parse(w.link); err == nil {
			name = conv.FileName(u.Path)
		}
	}
	if opaqueNameRE.MatchString(name) {
		name = "adjunto-" + name[:min(len(name), 8)]
	}
	if name == "" {
		name = "adjunto"
	}
	if path.Ext(name) == "" {
		kind, _, _ := strings.Cut(http.DetectContentType(data), ";")
		name += sniffedExt[kind]
	}
	return name
}

// rewriteLinks escribe lo copiado. Un sitio que solo guarda imágenes (files false) cambia solo las apariciones que lo
// enseñan como imagen.
func rewriteLinks(body string, links []textLink, byLink map[string]*wanted, files bool) string {
	var b strings.Builder
	done := 0
	for _, l := range links {
		w := byLink[l.url]
		if w == nil || w.path == "" || l.start < done {
			continue
		}
		from, to, with := l.start, l.end, w.path
		switch l.kind {
		case linkImage:
			if !w.picture && l.bang >= done { // no es una imagen: queda como enlace de descarga
				b.WriteString(body[done:l.bang])
				done = l.bang + 1
			}
		case linkHTMLImage:
			if !w.picture { // no se puede ver en la página: en su sitio va el enlace para descargarla
				open := strings.LastIndex(strings.ToLower(body[done:l.start]), "<img")
				end := strings.IndexByte(body[l.end:], '>')
				if !w.asTag || open < 0 || end < 0 || strings.IndexByte(body[l.end:l.end+end], '\n') >= 0 {
					continue
				}
				from, to, with = done+open, l.end+end+1, "["+mdText(w.name)+"]("+w.path+")"
			}
		case linkDest:
			if w.picture && !files {
				continue
			}
		case linkBare:
			if !files {
				continue
			}
			with = "[" + w.name + "](" + w.path + ")"
		case linkAngle:
			if !files {
				continue
			}
			from, to, with = from-1, to+1, "["+w.name+"]("+w.path+")"
		}
		b.WriteString(body[done:from])
		b.WriteString(with)
		done = to
	}
	b.WriteString(body[done:])
	return b.String()
}
