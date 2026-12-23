// Package revisarenlaces dice qué enlaces relativos de los documentos Markdown del repositorio no llevan a ninguna parte: un
// archivo que se movió o un título que cambió dejan rota la documentación que los nombraba. Solo mira enlaces a archivos,
// carpetas y secciones del propio proyecto; las direcciones de fuera no se visitan.
package revisarenlaces

import (
	"bytes"
	"context"
	"html"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/md"
)

const (
	maxDocs      = 300
	maxDocBytes  = 256 << 10
	maxAllBytes  = 4 << 20
	maxBrokenDoc = 200
	maxDestRunes = 200
)

// DocBrokenLink es un enlace que no lleva a nada.
type DocBrokenLink struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Target string `json:"target"`
	// Suggestion es la ruta del proyecto que probablemente se quería, si hay una sola candidata.
	Suggestion string `json:"suggestion,omitempty"`
	// Section dice que el archivo está y lo que falta es la sección a la que apunta el «#».
	Section bool `json:"section,omitempty"`
}

// DocLinksReport es el resultado.
type DocLinksReport struct {
	Checked int             `json:"checked"` // documentos mirados
	Total   int             `json:"total"`   // documentos Markdown del proyecto
	Broken  []DocBrokenLink `json:"broken"`
	// Truncated dice que quedaron documentos o enlaces sin dar.
	Truncated bool `json:"truncated"`
}

// Check revisa los documentos de files. read devuelve como mucho max bytes de un archivo y si está entero.
func Check(ctx context.Context, files []string, read func(path string, max int) (data []byte, whole, ok bool)) (out DocLinksReport) {
	defer ajeno.Red("enlaces", func(error) { out = DocLinksReport{Broken: []DocBrokenLink{}, Truncated: true} })
	return checkHere(ctx, files, read)
}

func checkHere(ctx context.Context, files []string, read func(path string, max int) (data []byte, whole, ok bool)) DocLinksReport {
	out := DocLinksReport{Broken: []DocBrokenLink{}}
	tree := index(files)
	docs := []string{}
	for _, f := range files {
		if isDoc(f) {
			docs = append(docs, f)
		}
	}
	slices.Sort(docs)
	out.Total = len(docs)
	left := maxAllBytes
	bodies, order := map[string]string{}, []string{}
	for _, doc := range docs {
		if out.Checked == maxDocs || left <= 0 || ctx.Err() != nil {
			out.Truncated = true
			break
		}
		data, whole, ok := read(doc, min(maxDocBytes, left))
		if !ok || !whole || bytes.IndexByte(data, 0) >= 0 {
			out.Truncated = out.Truncated || ok && !whole
			continue
		}
		left -= len(data)
		bodies[doc] = string(data)
		order = append(order, doc)
	}
	sections := anchorsOf(ctx, bodies)
	for _, doc := range order {
		if ctx.Err() != nil {
			out.Truncated = true
			break
		}
		src := bodies[doc]
		refs, err := md.WikiRefs(ctx, src)
		if err != nil {
			out.Truncated = true
			continue
		}
		out.Checked++
		line, seen := 1, 0
		for _, ref := range refs {
			if ref.Kind == md.WikiRefBrackets {
				continue
			}
			broken, found := check(doc, ref.Text, tree, sections)
			if !found {
				continue
			}
			if len(out.Broken) == maxBrokenDoc {
				out.Truncated = true
				return out
			}
			line += strings.Count(src[seen:ref.Start], "\n") // las referencias vienen en orden
			seen = ref.Start
			dest := []rune(ref.Text)
			if len(dest) > maxDestRunes {
				dest = dest[:maxDestRunes]
			}
			broken.Path, broken.Line, broken.Target = doc, line, string(dest)
			out.Broken = append(out.Broken, broken)
		}
	}
	return out
}

// check dice si el destino dest escrito en doc está roto y en qué.
func check(doc, dest string, tree treeIndex, sections func(doc string) map[string]bool) (DocBrokenLink, bool) {
	_, fragment, _ := strings.Cut(strings.TrimSpace(dest), "#")
	target, inside := resolve(doc, dest)
	if strings.HasPrefix(strings.TrimSpace(dest), "#") {
		target, inside = doc, true
	}
	if !inside {
		return DocBrokenLink{}, false
	}
	if !tree.has(target) {
		return DocBrokenLink{Suggestion: tree.guess(target)}, true
	}
	if fragment == "" || lineAnchor.MatchString(fragment) {
		return DocBrokenLink{}, false
	}
	if ids := sections(target); ids != nil && !md.AnchorReaches(fragment, ids) {
		return DocBrokenLink{Section: true}, true
	}
	return DocBrokenLink{}, false
}

// lineAnchor es un «#L10» o «#L10-L20»: apunta a líneas, no a un título.
var lineAnchor = regexp.MustCompile(`^L\d+(-L?\d+)?$`)

// ownID es un ancla escrita a mano en HTML: el documento que las usa no se puede comprobar por sus títulos.
var ownID = regexp.MustCompile(`(?i)<[a-z][^<>]*\s(id|name)\s*=`)

// anchorsOf dice las secciones de un documento, calculadas una vez. nil: no se sabe y sus «#» no se dan por rotos.
func anchorsOf(ctx context.Context, bodies map[string]string) func(doc string) map[string]bool {
	seen := map[string]map[string]bool{}
	return func(doc string) map[string]bool {
		if ids, ok := seen[doc]; ok {
			return ids
		}
		var ids map[string]bool
		if body, found := bodies[doc]; found && !ownID.MatchString(body) {
			if got, ok := md.WikiAnchors(ctx, body); ok {
				ids = got
			}
		}
		seen[doc] = ids
		return ids
	}
}

// isDoc dice si f es un documento Markdown que mantiene el proyecto (no el de una dependencia copiada).
func isDoc(f string) bool {
	switch strings.ToLower(path.Ext(f)) {
	case ".md", ".markdown":
	default:
		return false
	}
	for _, seg := range strings.Split(path.Dir(f), "/") {
		if seg == "node_modules" || seg == "vendor" || seg == "third_party" || seg == "testdata" {
			return false
		}
	}
	return true
}

// resolve es la ruta del proyecto a la que apunta dest escrito en doc. inside false: no es un enlace a un archivo del
// proyecto (otra web, una sección, una ruta del sitio o algo que sale del repositorio).
func resolve(doc, dest string) (string, bool) {
	dest = strings.TrimSpace(html.UnescapeString(dest))
	if i := strings.IndexAny(dest, "?#"); i >= 0 {
		dest = dest[:i]
	}
	if dest == "" || strings.HasPrefix(dest, "/") {
		return "", false
	}
	if first, _, _ := strings.Cut(dest, "/"); strings.Contains(first, ":") {
		return "", false
	}
	if p, err := url.PathUnescape(dest); err == nil {
		dest = p
	}
	joined := path.Join(path.Dir(doc), dest)
	if joined == ".." || strings.HasPrefix(joined, "../") {
		return "", false
	}
	return joined, true
}

type treeIndex struct {
	all    map[string]bool
	folded map[string][]string // ruta en minúsculas
	byName map[string][]string // nombre de archivo en minúsculas
}

func index(files []string) treeIndex {
	t := treeIndex{all: map[string]bool{".": true}, folded: map[string][]string{}, byName: map[string][]string{}}
	for _, f := range files {
		t.folded[strings.ToLower(f)] = append(t.folded[strings.ToLower(f)], f)
		name := strings.ToLower(path.Base(f))
		t.byName[name] = append(t.byName[name], f)
		for p := f; p != "." && p != "/" && !t.all[p]; p = path.Dir(p) {
			t.all[p] = true
		}
	}
	return t
}

func (t treeIndex) has(p string) bool { return t.all[p] }

// guess es la única ruta que se parece a p: la misma con otras mayúsculas o el único archivo con ese nombre.
func (t treeIndex) guess(p string) string {
	if same := t.folded[strings.ToLower(p)]; len(same) == 1 {
		return same[0]
	}
	if same := t.byName[strings.ToLower(path.Base(p))]; len(same) == 1 {
		return same[0]
	}
	return ""
}
