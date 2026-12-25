package md

// Las direcciones que escribe una persona (enlaces e imágenes), resueltas contra el sitio donde vive su documento.

import (
	"context"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// HTMLOptions dice desde dónde se lee un README, para resolver sus direcciones relativas.
type HTMLOptions struct {
	Ctx      context.Context // de quién es la pintada, para repartir el pintor; sin él, del servidor
	Dir      string          // carpeta del documento dentro del proyecto
	FileBase string          // prefijo de la página de un archivo («/equipo/jig/archivo/@12»)
	RawBase  string          // prefijo del contenido crudo, para imágenes («/equipo/jig/crudo/@12»)
	Full     string          // dónde ver el archivo entero, si es demasiado grande para pintarlo
	NoMath   bool            // las fórmulas quedan como texto (feeds: sus lectores no pintan MathML)
	// Autolinks son las referencias automáticas del proyecto (autoenlaces.go). Solo las notas de versión: en los archivos de un
	// proyecto, como un README, el texto se enseña como está escrito.
	Autolinks []Autolink
	// FrontMatter pinta como tabla el bloque YAML con que empieza un documento (portadilla.go). Para archivos, no conversaciones:
	// allí una raya es una raya.
	FrontMatter bool
}

// idPrefix va delante de los ids que salen de un documento: nadie pisa las anclas de jighub.
const idPrefix = "u-"

const maxID = 120

// imageProxy convierte una imagen externa en una dirección de jighub. Sin él, las imágenes externas no se muestran.
var imageProxy atomic.Pointer[func(string) string]

// SetImageProxy dice cómo se sirve una imagen de fuera sin que el lector toque la máquina de un tercero.
func SetImageProxy(f func(string) string) {
	if f == nil {
		imageProxy.Store(nil)
		return
	}
	imageProxy.Store(&f)
}

func proxied(u string) string {
	if f := imageProxy.Load(); f != nil {
		return (*f)(u)
	}
	return ""
}

// cleanURL quita los espacios de alrededor y rechaza direcciones con caracteres de control (que los navegadores ignoran y
// sirven para disfrazar `javascript:`).
func cleanURL(v string) (*url.URL, string, bool) {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 4096 {
		return nil, "", false
	}
	for _, r := range v {
		if r < ' ' || r == 0x7f || r == '\\' {
			return nil, "", false
		}
	}
	u, err := url.Parse(v)
	if err != nil {
		return nil, "", false
	}
	return u, v, true
}

func external(u string) bool {
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "//")
}

// absolute da esquema a una dirección «//otro.sitio/x».
func absolute(u string) string {
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	return u
}

type resolver struct {
	o    HTMLOptions
	user *userHTML // no nil: se pinta el HTML escrito a mano (html.go)
}

var reLineFragment = regexp.MustCompile(`^L[1-9]\d{0,6}(-L?[1-9]\d{0,6})?$`)

// link es el destino de un enlace: http, https, mailto, anclaje o ruta del proyecto. "" lo deja sin enlace.
func (s *resolver) link(v string) string {
	u, raw, ok := cleanURL(v)
	if !ok {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return raw
	case "":
	default:
		return ""
	}
	if u.Host != "" {
		return "https:" + raw // «//otro.sitio/x»
	}
	if id, anchor := strings.CutPrefix(raw, "#"); anchor {
		// El tope cuenta letras, no los «%C3%B3» con los que llega cada tilde.
		letras, err := url.PathUnescape(id)
		if id == "" || err != nil || utf8.RuneCountInString(letras) > maxID {
			return "#"
		}
		return "#" + idPrefix + strings.TrimPrefix(id, idPrefix)
	}
	if strings.HasPrefix(raw, "?") {
		return raw
	}
	content, code := asked(u, s.o.RawBase)
	if content {
		return s.relative(u, s.o.RawBase)
	}
	out := s.relative(u, s.o.FileBase)
	if out != "" && code != "" {
		return out + code
	}
	if out != "" && u.Fragment != "" {
		out += "#" + idPrefix + url.PathEscape(strings.TrimPrefix(u.Fragment, idPrefix))
	}
	return out
}

// asked dice qué piden, como en GitHub, la consulta y el ancla de un enlace a un archivo. raw: su contenido («?raw=true»).
// code: lo que va tras la ruta para verlo como código («?plain=1», o un ancla de líneas como «#L10-L20»), o "".
func asked(u *url.URL, rawBase string) (raw bool, code string) {
	query := u.Query()
	if v := query.Get("raw"); (v == "true" || v == "1") && rawBase != "" {
		return true, ""
	}
	// Las líneas son del código, no un título: el ancla va tal cual y se pide la vista con líneas.
	if reLineFragment.MatchString(u.Fragment) {
		return false, "?fuente=1#" + u.Fragment
	}
	if query.Get("plain") == "1" && u.Fragment == "" {
		return false, "?fuente=1"
	}
	return false, ""
}

// image es el origen de una imagen: la de fuera va por el proxy y la relativa sale del proyecto. "" la descarta. El ancla
// `#gh-dark-mode-only` o `#gh-light-mode-only` de GitHub se conserva: la hoja de estilos enseña la imagen solo en ese tema.
func (s *resolver) image(v string) string {
	out := s.imageSource(v)
	if _, frag, _ := strings.Cut(strings.TrimSpace(v), "#"); out != "" && (frag == "gh-dark-mode-only" || frag == "gh-light-mode-only") {
		out += "#" + frag
	}
	return out
}

func (s *resolver) imageSource(v string) string {
	u, raw, ok := cleanURL(v)
	if !ok {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return proxied(raw)
	case "":
	default:
		return ""
	}
	if u.Host != "" {
		return proxied("https:" + raw)
	}
	return s.relative(u, s.o.RawBase)
}

// relative resuelve una ruta del documento contra la carpeta en la que vive; "" si se sale del proyecto.
func (s *resolver) relative(u *url.URL, base string) string {
	p := u.Path
	if p == "" || base == "" {
		return ""
	}
	var joined string
	if strings.HasPrefix(p, "/") {
		joined = path.Clean(strings.TrimPrefix(p, "/"))
	} else {
		joined = path.Join(s.o.Dir, p)
	}
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return ""
	}
	if joined == "." {
		return base
	}
	return base + "/" + (&url.URL{Path: joined}).EscapedPath()
}

// readmeLinks reescribe los enlaces e imágenes de markdown de un README: lo que no tiene destino permitido se queda en su
// texto (un enlace) o se va (una imagen).
type readmeLinks struct{}

func (readmeLinks) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	o, _ := pc.Get(keyHTMLOpts).(HTMLOptions)
	res := &resolver{o: o}
	src := reader.Source()
	var found []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch n.Kind() {
			case ast.KindLink, ast.KindImage, ast.KindAutoLink:
				found = append(found, n)
			}
		}
		return ast.WalkContinue, nil
	})
	for _, n := range found {
		parent := n.Parent()
		switch v := n.(type) {
		case *ast.Link:
			if u := res.link(string(util.URLEscape(v.Destination, true))); u != "" {
				v.Destination = []byte(u)
				continue
			}
			for c := v.FirstChild(); c != nil; {
				next := c.NextSibling()
				parent.InsertBefore(parent, v, c)
				c = next
			}
			parent.RemoveChild(parent, v)
		case *ast.Image:
			if dest := string(util.URLEscape(v.Destination, true)); isVideo(dest) {
				if u := res.file(dest); u != "" {
					parent.ReplaceChild(parent, v, &videoNode{src: u, label: nodeText(v, src)})
					continue
				}
			}
			if dest := string(util.URLEscape(v.Destination, true)); isAudio(dest) {
				// El audio no tiene reproductor dentro de un documento: un enlace a su página, que sí lo tiene.
				if u := res.link(dest); u != "" {
					parent.ReplaceChild(parent, v, audioLink(v, u, src))
					continue
				}
			}
			u := res.image(string(util.URLEscape(v.Destination, true)))
			if u == "" {
				parent.RemoveChild(parent, v)
				continue
			}
			v.Destination = []byte(u)
			v.SetAttributeString("loading", []byte("lazy"))
			v.SetAttributeString("decoding", []byte("async"))
		case *ast.AutoLink:
			if v.AutoLinkType == ast.AutoLinkURL && res.link(string(v.URL(src))) == "" {
				parent.ReplaceChild(parent, v, ast.NewString(v.Label(src)))
			}
		}
	}
}
