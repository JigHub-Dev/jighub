package textos

// Salidas de las páginas de error y de una sesión que terminó (web/errores_salidas.go).
var (
	ErroresSalidaSesion       = t("Your session ended. Sign in and we’ll take you back to where you were.", "Tu sesión terminó. Entra y te llevamos a donde ibas.")
	ErroresSalidaSesionEnvio  = t("Your session ended and what you sent wasn’t saved. Sign in, we’ll take you back to the page, and send it again.", "Tu sesión terminó y lo que enviaste no se guardó. Entra, te llevamos a la página y vuelve a enviarlo.")
	ErroresSalidaNoAdmite     = t("This page doesn’t accept that submission", "Esta página no admite ese envío")
	ErroresSalidaNoAdmiteQue  = t("Nothing was changed. Go back, reload the page and try again.", "No se cambió nada. Vuelve, recarga la página y prueba otra vez.")
	ErroresSalidaOrigen       = t("We couldn’t check where this came from", "No pudimos comprobar de dónde venía el envío")
	ErroresSalidaMuchasSubida = t("Too many uploads at once", "Demasiadas subidas a la vez")
)
