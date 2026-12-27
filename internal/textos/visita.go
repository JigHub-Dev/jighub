package textos

import "jighub/internal/idioma"

// Lo que se le dice a quien llega sin cuenta desde un enlace que le han pasado.
var (
	VisitaPidePagina        = t("The page you opened needs an account. Sign in and we’ll take you to it.", "La página que abriste pide una cuenta. Entra y te llevamos a ella.")
	VisitaProyectosPublicos = t("Browse public projects", "Ver proyectos públicos")
	VisitaRango             = idioma.Nuevo2[uint64, uint64]("@%d to @%d", "@%d a @%d")
)
