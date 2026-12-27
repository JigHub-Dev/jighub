package textos

// Lo que se dice cuando una lectura falla, para que no parezca que no hay nada (internal/web, de la h a la z).
var (
	ErroresHRecarga          = t("Reload the page in a moment.", "Recarga la página dentro de un momento.")
	ErroresHAjustesPropuesta = t("We couldn’t read the proposal settings, so they aren’t shown. Reload the page before changing them.", "No pudimos leer los ajustes de las propuestas y por eso no se muestran. Recarga la página antes de cambiarlos.")
	ErroresHPresentacion     = t("We couldn’t read your status, links, README and pinned projects, so they aren’t shown. Reload the page before editing them.", "No pudimos leer el estado, los enlaces, el README ni los fijados y por eso no se muestran. Recarga la página antes de cambiarlos.")
	ErroresHBloqueos         = t("We couldn’t read who is blocked", "No pudimos leer quién está bloqueado")
	ErroresHActividad        = t("We couldn’t read the recent activity. Reload the page to see it.", "No pudimos leer la actividad reciente. Recarga la página para verla.")
	ErroresHArchivos         = t("We couldn’t read the files of this release. Reload the page to see them.", "No pudimos leer los archivos de esta versión. Recarga la página para verlos.")
	ErroresHInvitaciones     = t("We couldn’t read the pending invitations: there may be some. Reload the page.", "No pudimos leer las invitaciones pendientes: puede haber alguna. Recarga la página.")
	ErroresHEnlaces          = t("We couldn’t read the invite links: some may still be open. Reload the page.", "No pudimos leer los enlaces de invitación: puede haber alguno abierto. Recarga la página.")
	ErroresHApelaciones      = t("We couldn’t read the appeals: there may be some waiting. Reload the page.", "No pudimos leer las apelaciones: puede haber alguna esperando. Recarga la página.")
	ErroresHInicioTitular    = t("We couldn’t read everything.", "No pudimos leerlo todo.")
	ErroresHInicio           = t("We couldn’t read part of this page: what is missing here may not be empty. Reload it.", "No pudimos leer parte de esta página: lo que falta aquí puede no estar vacío. Recárgala.")
	ErroresHDiscusiones      = t("We couldn’t read the discussions", "No pudimos leer las discusiones")
	ErroresHHitos            = t("We couldn’t read the milestones", "No pudimos leer los hitos")
	ErroresHCifras           = t("We couldn’t read what would be lost", "No pudimos leer qué se perdería")
)
