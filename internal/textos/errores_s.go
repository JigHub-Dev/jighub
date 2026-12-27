package textos

// Más lecturas que fallan y no deben parecer que no hay nada ni que no se puede ver.
var (
	ErroresSCitado = t("We couldn’t read a project mentioned in this issue, so something may be missing or show as one you can’t read. Reload the page.",
		"No pudimos leer un proyecto citado en este issue: puede faltar algo o salir como de un proyecto que no puedes leer. Recarga la página.")
	ErroresSCambio   = t("A change we couldn’t check", "Un cambio que no pudimos comprobar")
	ErroresSDestinos = t("We couldn’t read which projects issues can be transferred to. Reload the page.",
		"No pudimos leer a qué proyectos se pueden transferir los issues. Recarga la página.")
)
