package textos

// Avisos de algo que no se pudo leer y que, vacío, parecería cierto.
var (
	ErroresQParadaSinLeer = t("Couldn’t check whether the swarm is stopped. Reload the page before assuming it’s running.",
		"No se pudo comprobar si el enjambre está parado. Recarga la página antes de darlo por en marcha.")
	ErroresQRelacionSinLeer = t("Couldn’t check whether you follow or have blocked this account. Reload the page.",
		"No se pudo comprobar si sigues o bloqueaste esta cuenta. Recarga la página.")
	ErroresQSeguirOrgSinLeer = t("Couldn’t check whether you follow this organization. Reload the page.",
		"No se pudo comprobar si sigues esta organización. Recarga la página.")
	ErroresQOrgProyectosSinLeer = t("Couldn’t read this organization’s projects. Reload the page.",
		"No se pudieron leer los proyectos de esta organización. Recarga la página.")
	ErroresQOrgDatosSinLeer = t("Couldn’t read all of the organization’s links, contact or verified domain. Reload the page.",
		"No se pudieron leer los enlaces, el contacto o el dominio verificado de la organización. Recarga la página.")
	ErroresQUltimaSinLeer = t("Couldn’t check which version is the latest. Reload the page.",
		"No se pudo comprobar cuál es la última versión. Recarga la página.")
	ErroresQDuenoSinLeer = t("Couldn’t read who is handling the incident. Reload the page.",
		"No se pudo leer quién lleva el incidente. Recarga la página.")
	ErroresQCorridasSinLeer = t("Couldn’t read the test runs. Reload the page.",
		"No se pudieron leer las corridas. Recarga la página.")
	ErroresQAvisosSinComprobar = t("Some notices are missing: couldn’t check whether you can see them. Reload the page.",
		"Faltan avisos: no se pudo comprobar si puedes verlos. Recarga la página.")
)
