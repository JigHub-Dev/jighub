package web

// Metadatos al compartir el enlace de un issue, una versión, una página de wiki o un tema (seo.go tiene la regla: sin sesión y
// solo de lo público). Los de un issue y una versión se ven bien al compartirlos pero no se indexan.

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/wiki"
)

// htmlComment son los comentarios que dejan las plantillas en el texto: la página no los enseña y la tarjeta tampoco.
var htmlComment = regexp.MustCompile(`(?s)<!--.*?(-->|$)`)

// La tarjeta es para quien llega sin sesión: sus frases van en el idioma de la instalación (context.Background), como en seo.go.

// shareText es el texto de la tarjeta: el del autor sin comentarios o, si no queda nada, la frase por omisión.
func shareText(src, fallback string) string {
	if t := strings.TrimSpace(htmlComment.ReplaceAllString(src, "")); t != "" {
		return t
	}
	return fallback
}

// metaShared es metaProject para compartir sin indexar.
func (s *Server) metaShared(ref vbase.ProjectRef, u *store.User, title, desc, pathq string) *ui.Meta {
	m := s.metaProject(context.Background(), ref, u, "article", title, desc, pathq)
	if m != nil {
		m.NoIndex = true
	}
	return m
}

// metaIssue son los de un issue. Una descripción oculta por moderación no sale.
func (s *Server) metaIssue(ref vbase.ProjectRef, u *store.User, vm vbase.IssueVM) *ui.Meta {
	full := ui.FullName(ref.Org.Slug, ref.Project.Slug)
	n := strconv.Itoa(vm.Issue.Number)
	raw := vm.X.Conv.Description.Raw
	if vm.X.Conv.Description.Hidden != nil {
		raw = ""
	}
	return s.metaShared(ref, u, "#"+n+" "+clipTitle(vm.Issue.Title, 80)+" · "+full, shareText(raw, textos.ComunidadPortalCompartirIssue.T(context.Background(), n, full)), ref.Base()+"/issues/"+n)
}

// metaRelease son los de una versión publicada; un borrador no tiene.
func (s *Server) metaRelease(ref vbase.ProjectRef, u *store.User, rel releases.Release) *ui.Meta {
	if rel.Draft {
		return nil
	}
	full := ui.FullName(ref.Org.Slug, ref.Project.Slug)
	fallback := textos.ComunidadPortalCompartirVersion.T(context.Background(), rel.Tag, full, strconv.FormatUint(rel.Tx, 10))
	return s.metaShared(ref, u, clipTitle(rel.Title, 80)+" · "+full, shareText(rel.NotesMD, fallback), ref.Base()+"/versiones/"+rel.Tag)
}

// shareLinks son los enlaces e imágenes de markdown y los [[enlaces]] de la wiki: en la tarjeta queda solo su texto.
var shareLinks = regexp.MustCompile(`!?\[([^\[\]]*)\]\([^()\s]*(?:\s+"[^"]*")?\)|\[\[([^\[\]]*)\]\]`)

// metaWiki son los de una página de la wiki. Una oculta por moderación no pone nada propio, mire quien mire.
func (s *Server) metaWiki(ref vbase.ProjectRef, u *store.User, doc wiki.Page) *ui.Meta {
	if doc.Hidden {
		return nil
	}
	full := ui.FullName(ref.Org.Slug, ref.Project.Slug)
	text := shareLinks.ReplaceAllString(htmlComment.ReplaceAllString(doc.Body, ""), "$1$2")
	return s.metaProject(context.Background(), ref, u, "article", clipTitle(doc.Title, 80)+" · "+textos.ComunidadPortalCompartirWikiDe.T(context.Background(), full),
		shareText(text, textos.ComunidadPortalCompartirPagina.T(context.Background(), full)), wikiBase(ref)+"/"+doc.Slug)
}

// metaWikiIndex es el índice de la wiki. Sin páginas a la vista no hay nada que compartir.
func (s *Server) metaWikiIndex(ref vbase.ProjectRef, u *store.User, pages []wiki.Item) *ui.Meta {
	for _, p := range pages {
		if !p.Hidden {
			full := ui.FullName(ref.Org.Slug, ref.Project.Slug)
			return s.metaProject(context.Background(), ref, u, "website", textos.ComunidadPortalCompartirWikiDe.T(context.Background(), full), textos.ComunidadPortalCompartirPaginas.T(context.Background(), full), wikiBase(ref))
		}
	}
	return nil
}

// metaTopic son los de la galería de un tema. Un tema sin proyectos públicos no pone nada propio: lo escrito en la dirección
// no sale en la tarjeta.
func (s *Server) metaTopic(u *store.User, topic string, total int, pathq string) *ui.Meta {
	if total == 0 {
		return nil
	}
	return s.metaSite(context.Background(), u, textos.ComunidadPortalCompartirTema.T(context.Background(), topic), textos.ComunidadPortalCompartirTemaDetalle.T(context.Background(), topic), pathq, false)
}
