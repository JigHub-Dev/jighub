package vcomunidad

import (
	"context"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// helpGroups son los grupos del índice, en su orden.
var HelpGroups = []string{"Empezar", "Conceptos de jig en la web", "Cuentas y permisos", "Comunidad"} // idioma: no (así los nombra la cabecera de cada página)

// GroupName es el nombre de un grupo del índice en el idioma de ctx.
func GroupName(ctx context.Context, group string) string { return helpGroupName(ctx, group) }

func helpGroupName(ctx context.Context, group string) string {
	names := []idioma.Texto{textos.ComunidadPortalAyudaGrupoEmpezar, textos.ComunidadPortalAyudaGrupoConceptos, textos.ComunidadPortalAyudaGrupoCuentas, textos.ComunidadPortalAyudaGrupoComunidad}
	if i := slices.Index(HelpGroups, group); i >= 0 {
		return names[i].T(ctx)
	}
	return group
}

// HelpHeading es un apartado (h2) de una página, para «En esta página».
type HelpHeading struct{ ID, Text string }

// HelpPage es una página de la documentación ya leída y renderizada.
type HelpPage struct {
	Slug, Title, Summary, Group string
	Order                       int
	Only                        string // «nube», «remoto», «sitios» o vacío (todas)
	HTML                        string // markdown renderizado y saneado por internal/md
	Headings                    []HelpHeading
	Readme                      []byte     `json:"-"` // fuente de las de «motor: readme»: su HTML escrito a mano lo pinta el pintor al servirla
	Parts                       []HelpPart `json:"-"` // los apartados, para la búsqueda (ayuda_apartados.go)
	Src                         string     `json:"-"` // el markdown ya relleno, para quien la lee por la API
	Plain                       string     `json:"-"` // texto sin marcas, para los resultados de la búsqueda
	FoldTitle, FoldSummary      string     `json:"-"`
	FoldPlain                   string     `json:"-"`
	// Aliases son las anclas en español de una página en inglés: cada una lleva al ancla que le toca.
	Aliases map[string]string `json:"-"`
}

// HelpSection es un grupo del índice con sus páginas.
type HelpSection struct {
	Title string
	Pages []*HelpPage
}

// Help es toda la documentación.
type Help struct {
	Pages    []*HelpPage // en el orden del índice
	Sections []HelpSection
	BySlug   map[string]*HelpPage `json:"-"`
	Only     []HelpFile           `json:"-"` // las páginas con «solo:», que no salen en todas las instalaciones
	Lang     idioma.Lengua        `json:"-"` // el de quien la lee; una página sin traducir va en español
}

// helpFile es un archivo de la documentación sin renderizar, con huecos que dependen de la instalación.
type HelpFile struct {
	Slug, Raw string
	Lang      idioma.Lengua // en el que está escrito
}

// Page devuelve una página por su dirección.
func (h *Help) Page(slug string) (*HelpPage, bool) {
	p, ok := h.BySlug[slug]
	return p, ok
}

// Neighbours da la página anterior y la siguiente en el orden del índice (nil si no hay).
func (h *Help) Neighbours(p *HelpPage) (prev, next *HelpPage) {
	for i, q := range h.Pages {
		if q == p {
			if i > 0 {
				prev = h.Pages[i-1]
			}
			if i+1 < len(h.Pages) {
				next = h.Pages[i+1]
			}
		}
	}
	return
}

// arrange ordena las páginas por grupo y número, y arma las secciones del índice.
func (h *Help) Arrange() {
	rank := map[string]int{}
	for i, g := range HelpGroups {
		rank[g] = i
	}
	sort.SliceStable(h.Pages, func(i, j int) bool {
		a, b := h.Pages[i], h.Pages[j]
		if rank[a.Group] != rank[b.Group] {
			return rank[a.Group] < rank[b.Group]
		}
		if a.Order != b.Order {
			return a.Order < b.Order
		}
		return a.Title < b.Title
	})
	for _, g := range HelpGroups {
		sec := HelpSection{Title: g}
		for _, p := range h.Pages {
			if p.Group == g {
				sec.Pages = append(sec.Pages, p)
			}
		}
		if len(sec.Pages) > 0 {
			h.Sections = append(h.Sections, sec)
		}
	}
}

// fold pasa a minúsculas y quita las tildes de las letras del español, letra por letra: el resultado tiene los mismos caracteres
// que el original, así que una posición en uno vale en el otro.
func Fold(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case 'á', 'Á':
			return 'a'
		case 'é', 'É':
			return 'e'
		case 'í', 'Í':
			return 'i'
		case 'ó', 'Ó':
			return 'o'
		case 'ú', 'Ú', 'ü', 'Ü':
			return 'u'
		case 'ñ', 'Ñ':
			return 'n'
		}
		return unicode.ToLower(r)
	}, s)
}

// HelpHit es un resultado de la búsqueda.
type HelpHit struct {
	Page    *HelpPage
	Score   int
	Snippet HelpSnippet
	// Anchor y Section son el apartado donde está lo buscado; vacíos, la página desde arriba.
	Anchor, Section string
}

// HelpSnippet es un fragmento del texto con lo encontrado aparte, para resaltarlo sin HTML en crudo.
type HelpSnippet struct{ Before, Match, After string }

// Search busca en títulos, resúmenes y texto. Todas las palabras deben aparecer (sin importar tildes ni mayúsculas). Un título pesa más
// que un resumen y este más que el cuerpo.
func (h *Help) Search(q string) []HelpHit {
	words := strings.Fields(Fold(q))
	if len(words) > 6 {
		words = words[:6]
	}
	if len(words) == 0 {
		return nil
	}
	var hits []HelpHit
	for _, p := range h.Pages {
		score, ok := 0, true
		for _, w := range words {
			n := strings.Count(p.FoldPlain, w)
			t := strings.Contains(p.FoldTitle, w)
			s := strings.Contains(p.FoldSummary, w)
			if n == 0 && !t && !s {
				ok = false
				break
			}
			score += min(n, 5)
			if t {
				score += 10
			}
			if s {
				score += 4
			}
		}
		if !ok {
			continue
		}
		hit := HelpHit{Page: p, Score: score}
		if part, rest := p.bestPart(words); part != nil {
			hit.Anchor, hit.Section = part.Id, part.Title
			hit.Snippet = snippetOf(part.Plain, part.FoldPlain, helpLead(part.Plain), rest)
		} else {
			hit.Snippet = snippetOf(p.Plain, p.FoldPlain, p.Summary, words)
		}
		hits = append(hits, hit)
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	return hits
}

// snippetOf toma unas 150 letras de un texto (plain, y folded sin tildes) alrededor de la primera palabra encontrada; sin
// coincidencia en él, fallback.
func snippetOf(text, folded, fallback string, words []string) HelpSnippet {
	best := -1
	for _, w := range words {
		if i := strings.Index(folded, w); i >= 0 {
			if r := utf8.RuneCountInString(folded[:i]); best < 0 || r < best {
				best = r
			}
		}
	}
	if best < 0 {
		return HelpSnippet{Before: fallback}
	}
	plain := []rune(text)
	w := []rune(words[0])
	for _, cand := range words {
		if i := strings.Index(folded, cand); i >= 0 && utf8.RuneCountInString(folded[:i]) == best {
			w = []rune(cand)
		}
	}
	mend := best + len(w) // el resaltado llega al final de la palabra
	for mend < len(plain) && (unicode.IsLetter(plain[mend]) || unicode.IsDigit(plain[mend])) {
		mend++
	}
	from, to := max(best-70, 0), min(mend+80, len(plain))
	for to < len(plain) && !unicode.IsSpace(plain[to]) { // ni al final
		to++
	}
	for from > 0 && from < best && !unicode.IsSpace(plain[from-1]) { // sin cortar una palabra al principio
		from++
	}
	pre, post := "", ""
	if from > 0 {
		pre = "…"
	}
	if to < len(plain) {
		post = "…"
	}
	return HelpSnippet{Before: pre + string(plain[from:best]), Match: string(plain[best:mend]), After: string(plain[mend:to]) + post}
}

// HelpIndexVM es el dato del índice y de los resultados de la búsqueda.
type HelpIndexVM struct {
	vbase.Page
	Sections []HelpSection
	Query    string
	Hits     []HelpHit
	LoggedIn bool
}

// HelpPageVM es el dato de una página de ayuda.
type HelpPageVM struct {
	vbase.Page
	P          *HelpPage
	Help       *Help
	Prev, Next *HelpPage
	Related    []*HelpPage
	Waiting    bool // no hubo sitio para pintar su HTML: se vuelve a pedir una vez
}

// helpHitsLabel es el título de la lista de resultados.
func helpHitsLabel(ctx context.Context, n int, q string) string {
	switch n {
	case 0:
		return textos.ComunidadPortalAyudaSinResultados.T(ctx, q)
	case 1:
		return textos.ComunidadPortalAyudaUnResultado.T(ctx, q)
	}
	return textos.ComunidadPortalAyudaResultados.T(ctx, idioma.Numero(ctx, n), q)
}

// helpAnchor es un id de ancla para el título de un grupo.
func helpAnchor(title string) string { return strings.ReplaceAll(Fold(title), " ", "-") }
