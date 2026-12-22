package md

import (
	"context"
	"net/url"
	"path"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Options dice dónde vive el markdown dentro del proyecto para resolver sus enlaces relativos.
//
//	Dir        carpeta del documento dentro del proyecto («docs/diseno», o «» en la raíz)
//	FileBase   prefijo de la página de un archivo o carpeta («/equipo/jig/archivo/@12»)
//	RawBase    prefijo del contenido crudo, para imágenes («/equipo/jig/crudo/@12»)
type Options struct {
	Ctx      context.Context // de quién es la pintada, para repartir el pintor; sin él, del servidor
	Dir      string
	FileBase string
	RawBase  string
}

// renderWithHere es RenderWith en este proceso (ver aparte.go).
func renderWithHere(src []byte, o Options) (string, error) {
	return bounded(src, "", func() (string, error) { return renderWith(src, o) })
}

func renderWith(src []byte, o Options) (string, error) {
	eng := goldmark.New(
		goldmark.WithExtensions(extension.GFM, noRawHTML{}),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
			parser.WithASTTransformers(util.Prioritized(&rewriter{o: o}, 100), util.Prioritized(demoteHeadings{}, 50)),
		),
		goldmark.WithRendererOptions(html.WithHardWraps()),
	)
	out, rest, err := convert(eng, src, "", func() parser.Context {
		pc := parser.NewContext(parser.WithIDs(&ids{used: map[string]int{}}))
		pc.Set(keyHTMLOpts, HTMLOptions{Dir: o.Dir, FileBase: o.FileBase, RawBase: o.RawBase})
		return pc
	})
	if err != nil {
		return "", err
	}
	return finish(out) + rest, nil
}

// finish son los retoques comunes a todo markdown renderizado.
func finish(out string) string {
	out = strings.ReplaceAll(out, `<a href="http`, `<a rel="noopener noreferrer nofollow ugc" href="http`)
	// Los bloques de código y las tablas anchas se desplazan en horizontal: con tabindex llegan al teclado.
	out = strings.ReplaceAll(out, "<pre><code", `<pre tabindex="0"><code`)
	return strings.ReplaceAll(out, "<table>", `<table tabindex="0">`)
}

type rewriter struct{ o Options }

func (r *rewriter) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.Link:
			v.Destination = []byte(r.resolve(string(v.Destination), r.o.FileBase))
		case *ast.Image:
			if d := string(v.Destination); external(d) {
				v.Destination = []byte(proxied(absolute(d)))
			} else {
				v.Destination = []byte(r.resolve(d, r.o.RawBase))
			}
		}
		return ast.WalkContinue, nil
	})
}

// resolve devuelve la dirección reescrita; "#" si el destino se sale del proyecto.
func (r *rewriter) resolve(dest, base string) string {
	if dest == "" || strings.HasPrefix(dest, "#") || base == "" {
		return dest
	}
	u, err := url.Parse(dest)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return dest // absoluta (http, mailto…): el saneador de goldmark ya filtra esquemas peligrosos
	}
	if strings.HasPrefix(dest, "//") {
		return dest
	}
	p := u.Path
	var joined string
	if strings.HasPrefix(p, "/") {
		joined = path.Clean(strings.TrimPrefix(p, "/"))
	} else {
		joined = path.Join(r.o.Dir, p)
	}
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return "#"
	}
	if joined == "." {
		joined = ""
	}
	out := base
	if joined != "" {
		out += "/" + (&url.URL{Path: joined}).EscapedPath()
	}
	if u.Fragment != "" {
		out += "#" + url.PathEscape(u.Fragment)
	}
	return out
}
