package migrate

// Traer una wiki de un archivo: el zip de una carpeta de Markdown (la wiki de GitHub clonada, o la que se baja de aquí). El zip
// es de gente de fuera: se acota su índice antes de abrirlo, ninguna ruta puede salirse de su sitio, nada se escribe en disco
// y solo se guardan las páginas en Markdown y las imágenes que alguna de ellas enseña, recodificadas. De un zip bajado de aquí
// entran además los archivos que enlazan, que solo se entregan como descarga. Lo demás se cuenta.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"jighub/internal/gallery"
	"jighub/internal/md"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

// WikiZipMax es lo más que pesa el zip que se sube.
const WikiZipMax = 16 << 20

const (
	wikiZipRecords    = 5000      // entradas del índice, con las que no se miran (.git y demás)
	wikiZipIndex      = 2 << 20   // lo que ocupa el índice
	wikiZipFiles      = 1500      // páginas, imágenes y otros archivos que se miran
	wikiZipPictures   = 300       // imágenes y archivos que se guardan
	wikiZipPictureSum = 100 << 20 // lo que suman descomprimidos
	wikiZipFileMax    = 25 << 20  // un archivo que no es imagen: el mismo tope que al migrar
	wikiZipNamed      = 20        // nombres de lo que no entró que se devuelven
)

// WikiZipResult es lo que pasó al traer un zip.
type WikiZipResult struct {
	Created, Existing, Images int
	Skipped                   []wiki.ImportSkipped // páginas que no entraron, y por qué
	Left                      []string             // otros archivos que no entraron (los primeros)
	More                      int                  // cuántos más, sin nombrar
}

func (r *WikiZipResult) leave(name, why string) {
	if len(r.Left) >= wikiZipNamed {
		r.More++
		return
	}
	if why != "" {
		name += ": " + why
	}
	r.Left = append(r.Left, name)
}

type wikiArchive struct {
	native bool // lo bajó jighub: sus enlaces ya son los de aquí
	pages  []SourcePage
	images map[string]*zip.File
	asFile map[string]string // las de images que no son imagen: su nombre de descarga (solo en un zip de aquí)
	out    WikiZipResult     // lo que ya se sabe que no entra
}

func zipRefused(msg string) error {
	return &wiki.Error{Status: http.StatusUnprocessableEntity, Msg: msg + " No se trajo nada."}
}

// checkZipEnd mira el final del zip antes de dárselo a archive/zip, que carga el índice entero en memoria. Sin zip64, con el
// índice justo delante del registro final y acotado.
func checkZipEnd(r io.ReaderAt, size int64) error {
	return checkZipEndMax(r, size, wikiZipRecords, wikiZipIndex)
}

// checkZipEndMax es checkZipEnd con otros topes de entradas y de índice.
func checkZipEndMax(r io.ReaderAt, size int64, maxRecords, maxIndex uint32) error {
	bad := zipRefused("Eso no es un zip, o está dañado.")
	n := min(size, 22+0xFFFF)
	if n < 22 {
		return bad
	}
	tail := make([]byte, n)
	if _, err := r.ReadAt(tail, size-n); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	at := bytes.LastIndex(tail, []byte("PK\x05\x06"))
	if at < 0 || at+22 > len(tail) {
		return bad
	}
	end, le := tail[at:], binary.LittleEndian
	records, dirSize, dirAt := le.Uint16(end[10:]), le.Uint32(end[12:]), le.Uint32(end[16:])
	if int(le.Uint16(end[20:]))+22 != len(end) || records == 0xFFFF || dirSize == 0xFFFFFFFF || dirAt == 0xFFFFFFFF ||
		int64(dirAt)+int64(dirSize) != size-int64(len(end)) {
		return bad
	}
	if uint32(records) > maxRecords || dirSize > maxIndex {
		return zipRefused("El zip lleva demasiados archivos (como mucho " + strconv.Itoa(int(maxRecords)) + ").")
	}
	return nil
}

// safeZipName dice si el nombre de una entrada es una ruta relativa que no sale de su sitio.
func safeZipName(name string) bool {
	if name == "" || len(name) > 300 || !utf8.ValidString(name) || strings.ContainsRune(name, '\\') || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	for i, seg := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." || i == 0 && strings.ContainsRune(seg, ':') {
			return false
		}
	}
	return true
}

func hiddenZipName(name string) bool {
	for _, seg := range strings.Split(name, "/") {
		if strings.HasPrefix(seg, ".") || seg == "__MACOSX" {
			return true
		}
	}
	return false
}

func zipIsPage(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".md" || ext == ".markdown"
}

func zipIsImage(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return strings.Contains("/"+name, "/-/imagen/") // así las guarda la descarga de aquí, sin extensión
}

// zipRoot es la carpeta común a todos los archivos (la que se comprimió), con su barra; vacía si no la hay.
func zipRoot(names []string) string {
	root := ""
	for i, n := range names {
		first, _, deep := strings.Cut(n, "/")
		if !deep || first == "-" || i > 0 && first+"/" != root {
			return ""
		}
		root = first + "/"
	}
	return root
}

// zipTitle es el título de la página de la ruta p (sin extensión): la carpeta delante, separada con « / ».
func zipTitle(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = strings.Join(strings.Fields(strings.TrimLeft(strings.ReplaceAll(seg, "-", " "), "_ ")), " ")
	}
	title := strings.Join(parts, " / ")
	if utf8.RuneCountInString(title) > wiki.MaxTitle {
		title = parts[len(parts)-1]
	}
	return title
}

func readZipFile(f *zip.File, max int) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, int64(max)+1))
}

// readWikiArchive abre y comprueba el zip: las páginas con su texto y las imágenes que hay.
func readWikiArchive(r io.ReaderAt, size int64) (*wikiArchive, error) {
	if size > WikiZipMax {
		return nil, &wiki.Error{Status: http.StatusRequestEntityTooLarge, Msg: "El zip pasa de " + strconv.Itoa(WikiZipMax>>20) + " MiB. Pártelo en varios: lo que ya esté no se duplica."}
	}
	if err := checkZipEnd(r, size); err != nil {
		return nil, err
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, zipRefused("Eso no es un zip, o está dañado.")
	}
	a := &wikiArchive{native: zr.Comment == wiki.ZipMark, images: map[string]*zip.File{}, asFile: map[string]string{}}
	var files []*zip.File
	var names []string
	seen := 0
	for _, f := range zr.File {
		if !safeZipName(f.Name) {
			return nil, zipRefused("El zip lleva una ruta que se sale de su sitio.")
		}
		if strings.HasSuffix(f.Name, "/") || hiddenZipName(f.Name) {
			continue
		}
		if seen++; seen > wikiZipFiles {
			return nil, zipRefused("El zip lleva más de " + strconv.Itoa(wikiZipFiles) + " archivos.")
		}
		switch {
		case f.Mode()&fs.ModeSymlink != 0:
			a.out.leave(f.Name, "es un enlace simbólico")
		case !zipIsPage(f.Name) && !zipIsImage(f.Name):
			a.out.leave(f.Name, "")
		case f.Flags&1 != 0 || f.Method != zip.Deflate && f.Method != zip.Store:
			return nil, zipRefused("El zip usa un cifrado o una compresión que no se admite.")
		default:
			files, names = append(files, f), append(names, f.Name)
		}
	}
	root := zipRoot(names)
	text := 0
	for _, f := range files {
		name := strings.TrimPrefix(f.Name, root)
		if !zipIsPage(name) {
			a.images[name] = f
			if a.native && f.Comment != "" && strings.HasPrefix(name, "-/imagen/") {
				a.asFile[name] = f.Comment
			}
			continue
		}
		key := strings.TrimSuffix(name, path.Ext(name))
		title := ""
		if a.native {
			title = f.Comment
		}
		if title == "" || !utf8.ValidString(title) {
			title = zipTitle(key)
		}
		skip := func(why string) { a.out.Skipped = append(a.out.Skipped, wiki.ImportSkipped{Title: name, Why: why}) }
		body, err := readZipFile(f, wiki.MaxBody)
		body = bytes.TrimPrefix(body, []byte("\ufeff"))
		switch {
		case err != nil:
			skip("no se pudo leer: el zip está dañado ahí")
		case len(body) > wiki.MaxBody:
			skip("pasa de 256 KiB")
		case !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0:
			skip("no es texto UTF-8")
		case len(bytes.TrimSpace(body)) == 0:
			skip("está vacía")
		case len(a.pages) >= wiki.MaxPages || text+len(body) > maxWikiBytes:
			skip("no cabe: la wiki admite " + strconv.Itoa(wiki.MaxPages) + " páginas")
		default:
			text += len(body)
			a.pages = append(a.pages, SourcePage{Path: key, Title: title, Body: string(body)})
		}
	}
	slices.SortFunc(a.pages, func(x, y SourcePage) int { return strings.Compare(x.Path, y.Path) })
	return a, nil
}

// image es la imagen del zip a la que apunta dest, escrito en la página from; vacía si no apunta a ninguna.
func (a *wikiArchive) image(from, dest string) string {
	dest = strings.TrimSpace(dest)
	if i := strings.IndexAny(dest, "?#"); i >= 0 {
		dest = dest[:i]
	}
	if first, _, _ := strings.Cut(dest, "/"); dest == "" || strings.HasPrefix(dest, "//") || strings.ContainsRune(first, ':') {
		return ""
	}
	if d, err := url.PathUnescape(dest); err == nil {
		dest = d
	}
	tries := []string{path.Join(path.Dir(from), dest), path.Clean(dest)}
	if strings.HasPrefix(dest, "/") {
		tries = []string{strings.TrimPrefix(path.Clean(dest), "/")}
		if _, after, ok := strings.Cut(dest, "/wiki/"); ok {
			tries = append(tries, path.Clean(after))
		}
	}
	for _, t := range tries {
		if a.images[t] != nil {
			return t
		}
	}
	return ""
}

// showImages cambia en body las imágenes y los archivos que están en el zip por la dirección que put les da aquí (vacía: se deja como estaba).
func (a *wikiArchive) showImages(ctx context.Context, from, body string, put func(name string) (string, error)) (string, error) {
	refs, err := md.WikiRefs(ctx, body)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	done := 0
	for _, ref := range refs {
		name := ""
		if ref.Kind == md.WikiRefBrackets {
			for _, part := range strings.Split(ref.Text, "|") {
				if name = a.image(from, part); name != "" {
					break
				}
			}
		} else {
			name = a.image(from, ref.Text)
		}
		if name == "" {
			continue
		}
		to, err := put(name)
		if err != nil {
			return "", err
		}
		if to == "" {
			continue
		}
		switch ref.Kind {
		case md.WikiRefImg:
			alt := strings.Map(func(c rune) rune {
				if c == '[' || c == ']' || c == '\n' || c == '\\' {
					return -1
				}
				return c
			}, ref.Alt)
			to = ref.Before + "![" + alt + "](" + to + ")" + ref.After
		case md.WikiRefBrackets:
			to = "![](" + to + ")"
		}
		b.WriteString(body[done:ref.Start])
		b.WriteString(to)
		done = ref.End
	}
	b.WriteString(body[done:])
	return b.String(), nil
}

// ImportWikiZip trae a la wiki de p las páginas del zip de size bytes, a nombre de who. Una página que ya existe no se toca.
func ImportWikiZip(ctx context.Context, svc *wiki.Service, p store.Project, who wiki.Who, r io.ReaderAt, size int64) (WikiZipResult, error) {
	release, err := svc.StartImport(ctx, p, who)
	if err != nil {
		return WikiZipResult{}, err
	}
	defer release()
	a, err := readWikiArchive(r, size)
	if err != nil {
		return WikiZipResult{}, err
	}
	out := a.out
	if len(a.pages) == 0 {
		if len(out.Skipped) == 0 {
			return out, zipRefused("El zip no lleva ninguna página en Markdown (.md).")
		}
		return out, nil
	}
	titles := wikiTitles(a.pages)
	known := map[string]string{}
	drafts := make([]wiki.Draft, len(a.pages))
	for i, pg := range a.pages {
		known[wikiKey(pg.Path)] = titles[i]
		drafts[i] = wiki.Draft{Title: titles[i], Body: pg.Body, Note: "Traída de un archivo"}
	}
	for i, pg := range a.pages { // en la wiki de GitHub se nombra por el archivo, esté en la carpeta que esté
		if k := wikiKey(path.Base(pg.Path)); known[k] == "" {
			known[k] = titles[i]
		}
	}
	stored, sum, total := map[string]string{}, 0, 0
	put := func(ctx context.Context, name string) (string, error) {
		if to, ok := stored[name]; ok {
			return to, nil
		}
		stored[name] = "" // cada archivo se intenta una vez
		if total >= wikiZipPictures {
			out.leave(name, "son más de "+strconv.Itoa(wikiZipPictures)+" imágenes y archivos")
			return "", nil
		}
		fileName, isFile := a.asFile[name]
		limit := gallery.MaxUploadBytes
		if isFile {
			limit = wikiZipFileMax
		}
		data, err := readZipFile(a.images[name], limit)
		if err != nil {
			out.leave(name, "no se pudo leer")
			return "", nil
		}
		if sum += len(data); sum > wikiZipPictureSum {
			out.leave(name, "las imágenes y los archivos pasan de 100 MiB")
			return "", nil
		}
		var id uuid.UUID
		var added bool
		if isFile {
			switch {
			case len(data) > wikiZipFileMax:
				out.leave(name, "el archivo pasa de "+strconv.Itoa(wikiZipFileMax>>20)+" MiB")
				return "", nil
			case len(data) == 0:
				out.leave(name, "está vacío")
				return "", nil
			}
			id, added, err = svc.ImportFile(ctx, p, who, fileName, data)
		} else {
			pic, perr := gallery.PreparePicture(ctx, data)
			var bad gallery.UploadError
			switch {
			case errors.As(perr, &bad), errors.Is(perr, gallery.ErrBroken):
				out.leave(name, perr.Error())
				return "", nil
			case perr != nil:
				return "", perr
			}
			base := path.Base(name)
			id, added, err = svc.ImportImage(ctx, p, who, strings.TrimSuffix(base, path.Ext(base)), pic)
		}
		var over *quota.Exceeded
		switch {
		case errors.As(err, &over), errors.Is(err, wiki.ErrImagesFull):
			out.leave(name, err.Error())
			return "", nil
		case err != nil:
			return "", err
		}
		total++
		if added {
			out.Images++
		}
		stored[name] = wiki.ImagePath(id)
		return stored[name], nil
	}
	res, err := svc.Import(ctx, p, who, drafts, func(ctx context.Context, i int, body string) (string, error) {
		if !a.native {
			var err error
			if body, err = rewriteWiki(ctx, body, a.pages[i].Path, known); err != nil {
				return "", err
			}
		}
		return a.showImages(ctx, a.pages[i].Path, body, func(name string) (string, error) { return put(ctx, name) })
	})
	out.Created, out.Existing = res.Created, res.Existing
	out.Skipped = append(out.Skipped, res.Skipped...)
	return out, err
}
