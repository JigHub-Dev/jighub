package textos

import "jighub/internal/idioma"

var _ = idioma.Nuevo

var (
	ComunidadPortalCompartirIssue       = idioma.Nuevo2[string, string]("Issue #%s in %s.", "Issue #%s de %s.")
	ComunidadPortalCompartirVersion     = idioma.Nuevo3[string, string, string]("Release %s of %s, at @%s.", "Versión %s de %s, en @%s.")
	ComunidadPortalCompartirWikiDe      = idioma.Nuevo1[string]("%s wiki", "Wiki de %s")
	ComunidadPortalCompartirPagina      = idioma.Nuevo1[string]("Page from the %s wiki.", "Página de la wiki de %s.")
	ComunidadPortalCompartirPaginas     = idioma.Nuevo1[string]("The pages of the %s wiki, on jighub.", "Las páginas de la wiki de %s, en jighub.")
	ComunidadPortalCompartirTema        = idioma.Nuevo1[string]("Projects about %s on jighub", "Proyectos sobre %s en jighub")
	ComunidadPortalCompartirTemaDetalle = idioma.Nuevo1[string]("Public jighub projects with the topic %s, with the status of their trunk.", "Proyectos públicos de jighub con el tema %s, con el estado de su tronco.")
)
