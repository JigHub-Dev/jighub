package wiki

// Qué enlaza a una página: las páginas cuyo texto lleva a ella, por su dirección de ahora o por una anterior que todavía la
// encuentra. Como los enlaces rotos (enlaces.go), se mira al pedirlo, sobre el texto de ahora y con los mismos topes.

import (
	"context"
	"strings"

	"jighub/internal/md"
	"jighub/internal/store"
)

// PageRef es una página nombrada.
type PageRef struct{ Slug, Title string }

// Backlinks es quién enlaza a una página.
type Backlinks struct {
	Page    PageRef   // la enlazada, con su nombre de ahora
	From    []PageRef // las que la enlazan, por título
	Old     []PageRef // las que todavía usan una dirección anterior (ella incluida): Relink las cambia
	Checked int       // páginas revisadas
	Total   int       // páginas que quien pide puede ver: si son más que las revisadas, el resto no cupo
}

// Backlinks da las páginas que who puede leer y enlazan a la de la dirección slug (o a la que antes la tenía). base es la
// ruta de la wiki (/org/proyecto/wiki).
func (s *Service) Backlinks(ctx context.Context, p store.Project, who Who, slug, base string) (Backlinks, error) {
	var out Backlinks
	page, moved, err := s.Get(ctx, p, who, slug) // comprueba el permiso de lectura
	if err == nil && moved != "" {
		page, _, err = s.Get(ctx, p, who, moved)
	}
	if err != nil {
		return out, err
	}
	out.Page = PageRef{Slug: page.Slug, Title: page.Title}
	release, ok := linkChecks.Acquire(ctx)
	if !ok {
		return out, ErrBusy
	}
	defer release()
	old, err := s.oldAddresses(ctx, p, page)
	if err != nil {
		return out, err
	}
	targets := map[string]bool{page.Slug: true}
	for a := range old {
		targets[a] = true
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
		if linksTo(refs, base, old) {
			out.Old = append(out.Old, PageRef{Slug: r.Slug, Title: r.Title})
		}
		if r.Slug == page.Slug {
			continue
		}
		if linksTo(refs, base, targets) {
			out.From = append(out.From, PageRef{Slug: r.Slug, Title: r.Title})
		}
	}
	return out, nil
}

// linksTo dice si alguno de refs lleva a una de las direcciones de targets.
func linksTo(refs []md.WikiRef, base string, targets map[string]bool) bool {
	for _, ref := range refs {
		switch ref.Kind {
		case md.WikiRefBrackets:
			target, _, _ := strings.Cut(ref.Text, "|")
			if targets[md.WikiSlug(target)] {
				return true
			}
		case md.WikiRefImg:
		default:
			if ref.Image {
				continue
			}
			rest, inside := insideWiki(ref.Text, base)
			if !inside {
				continue
			}
			slug, screen, deeper := strings.Cut(rest, "/")
			if targets[slug] && (!deeper || wikiScreen(screen)) {
				return true
			}
		}
	}
	return false
}
