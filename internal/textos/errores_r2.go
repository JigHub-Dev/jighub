package textos

// Lo que se dice cuando una lectura falla, para que no parezca que no existe, que es cero o que no hay nada.
var (
	ErroresR2Recarga    = t("Reload the page in a moment.", "Recarga la página en un momento.")
	ErroresR2Aplicacion = t("We couldn’t read the application", "No pudimos leer la aplicación")
	ErroresR2Dueno      = t("We couldn’t read who is handling the incident. Reload the page.", "No pudimos leer quién lleva el incidente. Recarga la página.")
	ErroresR2Seguidores = t("We couldn’t read how many people follow this organization.", "No pudimos leer cuántas personas siguen a esta organización.")
	ErroresR2Miembros   = t("We couldn’t read the members of this organization. Reload the page.", "No pudimos leer los miembros de esta organización. Recarga la página.")
	ErroresR2Cifras     = t("We couldn’t read the stars, watchers or forks of this project. Reload the page.",
		"No pudimos leer las estrellas, los observadores o los derivados de este proyecto. Recarga la página.")
)
