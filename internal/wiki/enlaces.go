package wiki

// Los enlaces rotos de la wiki: los que, leyendo una página, no llevan a ninguna parte (una página que nadie escribió o que se
// borró, una imagen que ya no está, una ruta mal escrita o una sección que la página de destino no tiene). Se miran al
// pedirlos, sobre el texto de ahora: nada que mantener al guardar. Lo de fuera de la wiki (otras webs, issues, cambios) no se
// comprueba.

import (
	"context"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/tope"
)

const (
	maxChecked = 8 << 20 // texto que se revisa de una vez
	maxBroken  = 500     // enlaces rotos que se devuelven
)

// ErrBusy es pedir la revisión cuando ya hay otras en marcha.
var ErrBusy = &Error{http.StatusServiceUnavailable, "Hay demasiadas revisiones de enlaces a la vez. Vuelve a pedirla en unos segundos."}

// Leer todos los textos cuesta: pocas revisiones a la vez y una por persona.
var linkChecks = tope.New(2, 1, 2*time.Second)

// BrokenLink es un enlace que no lleva a ninguna parte.
type BrokenLink struct {
	Slug, Title string // la página que lo tiene
	Target      string // lo que está escrito como destino
	Image       bool   // es una imagen
	Section     bool   // la página existe; lo que no está es la sección que va detrás de «#»
	Suggestion  string // dirección de la página que seguramente se quería; vacía si no se sabe
}

// LinkReport es el resultado de la revisión.
type LinkReport struct {
	Broken  []BrokenLink
	Checked int  // páginas revisadas
	Total   int  // páginas que quien pide puede ver: si son más que las revisadas, el resto no cupo
	More    bool // hay más enlaces rotos de los que van en Broken
}

// BrokenLinks revisa los enlaces de las páginas que who puede leer. base es la ruta de la wiki (/org/proyecto/wiki), la de los
// enlaces escritos enteros. Una página oculta por moderación cuenta, para quien no modera, como una que no existe.
func (s *Service) BrokenLinks(ctx context.Context, p store.Project, who Who, base string) (LinkReport, error) {
	var out LinkReport
	slugs, err := s.Slugs(ctx, p, who) // comprueba el permiso de lectura
	if err != nil {
		return out, err
	}
	release, ok := linkChecks.Acquire(ctx)
	if !ok {
		return out, ErrBusy
	}
	defer release()
	rows, err := s.q.ListWikiPageTexts(ctx, store.ListWikiPageTextsParams{ProjectID: p.ID, WithHidden: s.moderator(ctx, p, who), MaxBytes: maxChecked})
	if err != nil {
		return out, err
	}
	pictures, err := s.q.ListWikiImages(ctx, p.ID)
	if err != nil {
		return out, err
	}
	images := make(map[string]bool, len(pictures))
	for _, i := range pictures {
		images[i.ID.String()] = true
	}
	bodies := make(map[string]string, len(rows))
	for _, r := range rows {
		bodies[r.Slug] = r.Body
	}
	anchors := s.anchorsOf(ctx, p, bodies)
	for _, r := range rows {
		out.Total = int(r.Total)
		refs, err := md.WikiRefs(ctx, r.Body)
		if err != nil {
			return out, err
		}
		out.Checked++
		for _, b := range brokenIn(refs, base, r.Slug, slugs, images, anchors) {
			if len(out.Broken) == maxBroken {
				out.More = true
				break
			}
			b.Slug, b.Title = r.Slug, r.Title
			out.Broken = append(out.Broken, b)
		}
	}
	return out, nil
}

// anchorsOf dice las secciones de la página de una dirección, actual o vieja, pintando cada una una sola vez. nil: no se sabe
// (no cupo en la revisión, no se puede pintar o no se encontró) y sus «#» no se dan por rotos.
func (s *Service) anchorsOf(ctx context.Context, p store.Project, bodies map[string]string) func(slug string) map[string]bool {
	seen := map[string]map[string]bool{}
	return func(slug string) map[string]bool {
		if ids, ok := seen[slug]; ok {
			return ids
		}
		body, found := bodies[slug]
		if !found {
			if current, err := s.q.GetWikiAlias(ctx, store.GetWikiAliasParams{ProjectID: p.ID, Slug: slug}); err == nil {
				body, found = bodies[current]
			}
		}
		var ids map[string]bool
		if found {
			if got, ok := md.WikiAnchors(ctx, body); ok {
				ids = got
			}
		}
		seen[slug] = ids
		return ids
	}
}

// brokenIn son los destinos de refs que no llevan a nada, sin repetir. here es la página que los tiene; slugs va ordenado;
// images son las que hay, por id; anchors da las secciones de una página (nil: no se sabe).
func brokenIn(refs []md.WikiRef, base, here string, slugs []string, images map[string]bool, anchors func(slug string) map[string]bool) []BrokenLink {
	exists := func(slug string) bool {
		_, ok := slices.BinarySearch(slugs, slug)
		return ok
	}
	var out []BrokenLink
	seen := map[string]bool{}
	add := func(b BrokenLink) {
		if !seen[b.Target] {
			seen[b.Target] = true
			out = append(out, b)
		}
	}
	section := func(ref md.WikiRef, slug, fragment string) {
		if fragment == "" || anchors == nil {
			return
		}
		if ids := anchors(slug); ids != nil && !md.AnchorReaches(fragment, ids) {
			add(BrokenLink{Target: ref.Text, Section: true})
		}
	}
	for _, ref := range refs {
		if ref.Kind == md.WikiRefBrackets {
			// Como lo lee el pintor: «[[Título]]» o «[[Título|texto]]».
			target, label, piped := strings.Cut(ref.Text, "|")
			if !piped {
				label = ref.Text
			}
			if slug := md.WikiSlug(target); slug != "" && strings.TrimSpace(label) != "" && !exists(slug) {
				add(BrokenLink{Target: "[[" + strings.TrimSpace(target) + "]]"})
			}
			continue
		}
		_, fragment, _ := strings.Cut(strings.TrimSpace(ref.Text), "#")
		if strings.HasPrefix(strings.TrimSpace(ref.Text), "#") {
			section(ref, here, fragment)
			continue
		}
		rest, inside := insideWiki(ref.Text, base)
		if !inside {
			continue
		}
		if id, ok := strings.CutPrefix(rest, "-/imagen/"); ok {
			if !images[strings.ToLower(id)] {
				add(BrokenLink{Target: ref.Text, Image: true})
			}
			continue
		}
		if rest == "-" || strings.HasPrefix(rest, "-/") || rest == "nueva" { // pantallas de la propia wiki
			continue
		}
		slug, screen, deeper := strings.Cut(rest, "/")
		if exists(slug) && (!deeper || wikiScreen(screen)) {
			if !deeper {
				section(ref, slug, fragment)
			}
			continue
		}
		b := BrokenLink{Target: ref.Text, Image: ref.Kind == md.WikiRefImg}
		if name, err := url.PathUnescape(path.Base(rest)); err == nil {
			if guess := md.WikiSlug(strings.TrimSuffix(strings.TrimSuffix(name, ".md"), ".markdown")); guess != "" && exists(guess) {
				b.Suggestion = guess
			}
		}
		add(b)
	}
	return out
}

// wikiScreen dice si lo que va detrás de la dirección de una página es una de sus pantallas.
func wikiScreen(s string) bool {
	first, _, _ := strings.Cut(s, "/")
	return first == "editar" || first == "enlazan" || first == "historia" || first == "comparar" || first == "version"
}

// insideWiki es, de un destino que cae dentro de la wiki, lo que va detrás de base, sin «?» ni «#». ok false: va a otra web,
// a otra parte de jighub o a un punto de la misma página.
func insideWiki(dest, base string) (rest string, ok bool) {
	dest = strings.TrimSpace(dest)
	if i := strings.IndexAny(dest, "?#"); i >= 0 {
		dest = dest[:i]
	}
	if dest == "" || strings.HasPrefix(dest, "//") {
		return "", false
	}
	// Un «:» antes de la primera barra es un esquema (https:, mailto:, data:).
	if first, _, _ := strings.Cut(dest, "/"); strings.ContainsRune(first, ':') {
		return "", false
	}
	if dest[0] == '/' {
		rest, ok = strings.CutPrefix(dest, base+"/")
		return strings.TrimSuffix(rest, "/"), ok && rest != ""
	}
	for strings.HasPrefix(dest, "./") {
		dest = dest[2:]
	}
	if dest == "." || dest == ".." || strings.HasPrefix(dest, "../") {
		return "", false
	}
	dest = strings.TrimSuffix(dest, "/")
	return dest, dest != ""
}
