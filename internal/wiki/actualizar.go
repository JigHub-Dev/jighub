package wiki

// Actualizar los enlaces tras renombrar: la dirección vieja ya lleva a la página, pero las demás siguen diciendo el nombre de
// antes. Relink cambia en sus textos los enlaces a una dirección anterior por la de ahora, con una versión nueva por página.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ErrRelinkHidden: actualizar los enlaces a una página oculta escribiría su título en otras.
var ErrRelinkHidden = newError(http.StatusConflict, textos.IssuesDWikiErrEnlacesOculta)

const relinkNote = "Enlaces actualizados tras cambiar de nombre una página"

// Relinked es lo que hizo Relink.
type Relinked struct {
	Page    PageRef         // la enlazada, con su nombre de ahora
	Updated []PageRef       // las que se cambiaron
	Skipped []RelinkSkipped // las que no se pudieron cambiar, y por qué
	Checked int             // páginas revisadas
	Total   int             // páginas que quien pide puede ver: si son más que las revisadas, el resto no cupo
}

// RelinkSkipped es una página que no se pudo cambiar.
type RelinkSkipped struct {
	Slug, Title, Why string // Why, en español: lo lee la API
	err              *Error
}

// WhyIn es el porqué en el idioma de quien lo lee en la web.
func (r RelinkSkipped) WhyIn(ctx context.Context) string {
	if r.err != nil {
		return r.err.Mensaje(ctx)
	}
	return r.Why
}

// oldAddresses son las direcciones anteriores de la página que todavía llevan a ella: las que hoy no tiene otra página.
func (s *Service) oldAddresses(ctx context.Context, p store.Project, page Page) (map[string]bool, error) {
	old, err := s.q.ListWikiPageAliases(ctx, store.ListWikiPageAliasesParams{ProjectID: p.ID, PageID: page.ID})
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, a := range old {
		if a == page.Slug {
			continue
		}
		_, err := s.q.GetWikiPage(ctx, store.GetWikiPageParams{ProjectID: p.ID, Slug: a})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			out[a] = true
		case err != nil:
			return nil, err
		}
	}
	return out, nil
}

// relinkBody cambia en body (con refs, los de md.WikiRefs) los enlaces que van a una dirección de old para que vayan a la
// página to. base es la ruta de la wiki. Devuelve el texto y si cambió algo.
func relinkBody(body string, refs []md.WikiRef, base string, old map[string]bool, to PageRef) (string, bool) {
	var b strings.Builder
	done := 0
	for _, ref := range refs {
		var with string
		switch ref.Kind {
		case md.WikiRefBrackets:
			with = relinkBrackets(ref.Text, old, to)
		case md.WikiRefDest:
			if !ref.Image {
				with = relinkDest(ref.Text, base, old, to.Slug)
			}
		}
		if with == "" {
			continue
		}
		b.WriteString(body[done:ref.Start])
		b.WriteString(with)
		done = ref.End
	}
	if done == 0 {
		return body, false
	}
	b.WriteString(body[done:])
	return b.String(), true
}

// relinkBrackets es el `[[…]]` que sustituye al que lleva dentro inner; vacío si no va a una dirección de old.
func relinkBrackets(inner string, old map[string]bool, to PageRef) string {
	target, label, piped := strings.Cut(inner, "|")
	if !old[md.WikiSlug(target)] {
		return ""
	}
	sep := "|"
	if strings.HasSuffix(target, `\`) { // dentro de una tabla la barra va escapada
		target, sep = strings.TrimSuffix(target, `\`), `\|`
	}
	name := to.Title
	// El título vale como destino solo si de él sale la dirección de la página y cabe entre corchetes.
	if md.WikiSlug(name) != to.Slug || strings.ContainsAny(name, "[]|") {
		name = to.Slug
		if !piped { // sin texto propio se vería la dirección: se deja lo que se leía
			label, piped = strings.TrimSpace(target), true
		}
	}
	if !piped {
		return "[[" + name + "]]"
	}
	return "[[" + name + sep + label + "]]"
}

// relinkDest es el destino que sustituye a dest, el de un enlace de Markdown; vacío si no va a una dirección de old.
func relinkDest(dest, base string, old map[string]bool, slug string) string {
	rest, inside := insideWiki(dest, base)
	if !inside {
		return ""
	}
	was, screen, deeper := strings.Cut(rest, "/")
	if !old[was] || deeper && !wikiScreen(screen) {
		return ""
	}
	i := 0
	if strings.HasPrefix(dest, base+"/") {
		i = len(base) + 1
	}
	for strings.HasPrefix(dest[i:], "./") {
		i += 2
	}
	if !strings.HasPrefix(dest[i:], was) {
		return ""
	}
	return dest[:i] + slug + dest[i+len(was):]
}

// Relink actualiza, en las páginas que who puede leer, los enlaces que todavía usan una dirección anterior de la página slug.
// Cada página cambiada gana una versión, con los permisos y los topes de cualquier edición; si un tope corta a medias, lo ya
// cambiado se queda y repetir sigue por las que faltan. base es la ruta de la wiki (/org/proyecto/wiki).
func (s *Service) Relink(ctx context.Context, p store.Project, who Who, slug, base string) (Relinked, error) {
	var out Relinked
	if err := s.canEdit(ctx, p, who); err != nil {
		return out, err
	}
	page, moved, err := s.Get(ctx, p, who, slug)
	if err == nil && moved != "" {
		page, _, err = s.Get(ctx, p, who, moved)
	}
	if err != nil {
		return out, err
	}
	if page.Hidden {
		return out, ErrRelinkHidden
	}
	out.Page = PageRef{Slug: page.Slug, Title: page.Title}
	release, ok := linkChecks.Acquire(ctx)
	if !ok {
		return out, ErrBusy
	}
	defer release()
	old, err := s.oldAddresses(ctx, p, page)
	if err != nil || len(old) == 0 {
		return out, err
	}
	rows, err := s.q.ListWikiPageTexts(ctx, store.ListWikiPageTextsParams{ProjectID: p.ID, WithHidden: s.moderator(ctx, p, who), MaxBytes: maxChecked})
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out.Total = int(r.Total)
		out.Checked++
		refs, err := md.WikiRefs(ctx, r.Body)
		if err != nil {
			return out, err
		}
		if _, changes := relinkBody(r.Body, refs, base, old, out.Page); !changes {
			continue
		}
		// Se vuelve a leer: se guarda sobre lo que hay ahora, con su id y su versión.
		cur, gone, err := s.Get(ctx, p, who, r.Slug)
		if errors.Is(err, ErrNotFound) || err == nil && gone != "" {
			continue
		}
		if err != nil {
			return out, err
		}
		if refs, err = md.WikiRefs(ctx, cur.Body); err != nil {
			return out, err
		}
		body, changes := relinkBody(cur.Body, refs, base, old, out.Page)
		if !changes {
			continue
		}
		_, err = s.Save(ctx, p, who, cur.Slug, Seen{Page: cur.ID, Rev: cur.Rev, Title: cur.Title}, Draft{Title: cur.Title, Body: body, Note: relinkNote})
		var we *Error
		switch {
		case errors.As(err, &we):
			out.Skipped = append(out.Skipped, RelinkSkipped{Slug: cur.Slug, Title: cur.Title, Why: we.Msg, err: we})
		case err != nil:
			return out, err
		default:
			out.Updated = append(out.Updated, PageRef{Slug: cur.Slug, Title: cur.Title})
		}
	}
	return out, nil
}
