package textos

import "jighub/internal/idioma"

// Cortar de una vez lo que se perdió o se filtró, y ver qué se hizo con ello.
var (
	CuentasCortarSoloUnaPasskey = t("If your only passkey was on the lost device, add another one from here and then remove the old one, in", "Si tu única passkey estaba en el aparato perdido, añade otra desde este y después quita la vieja, en")
	CuentasCortarSeguridad      = t("Settings, Security", "Ajustes, Seguridad")
	CuentasCortarAgentesDeOrg   = idioma.Nuevo1[string]("This does not include your organizations’ agents (%s): close them below, one by one.", "Aquí no entran los agentes de tus organizaciones (%s): ciérralos más abajo, uno a uno.")
	CuentasCortarMiraRegistro   = t("Then check what was done with each thing in the", "Después mira qué se hizo con cada cosa en el")
	CuentasCortarRegistro       = t("security log", "registro de seguridad")
	CuentasCortarSigueAbierto   = t("Tokens, machines and applications were not touched.", "No se tocaron tokens, máquinas ni aplicaciones.")
	CuentasCortarQueHizo        = t("What it did", "Qué hizo")
	CuentasCortarQueHizoDe      = idioma.Nuevo1[string]("What “%s” did", "Qué hizo «%s»")
	CuentasCortarCerradoHace    = idioma.Nuevo1[int]("Closed in the last %d days", "Cerrado en los últimos %d días")
	CuentasCortarCerrado        = t("closed", "cerrado")
	CuentasCortarSigueActivo    = t("still active", "sigue activo")
	CuentasCortarUltimoDesde    = idioma.Nuevo1[string]("from %s", "desde %s")
	CuentasCortarCon            = idioma.Nuevo1[string]("with “%s”", "con «%s»")
	CuentasCortarLoDe           = idioma.Nuevo1[string]("Everything about “%s”", "Todo lo de «%s»")
	CuentasCortarSinLecturas    = t("Here you see what gets logged about this credential: when it was created, when it was used to get a jig token, changes to access and what else was done with it, without naming the project. Reading and the everyday use of a jig session are not logged: above you have when and from where it was last used. What it landed or wrote is in each project’s history, under the account’s name.", "Aquí sale lo que queda apuntado de esta credencial: cuándo se creó, cuándo se cambió por un token de jig, los cambios de accesos y lo demás que se hizo con ella, sin nombrar el proyecto. Leer y el uso diario de una sesión de jig no se apuntan: arriba está cuándo y desde dónde se usó por última vez. Lo que haya entrado o escrito está en la historia de cada proyecto, a nombre de la cuenta.")
	CuentasCortarSinLineas      = t("Nothing was logged with it in these dates.", "No quedó nada apuntado de ella en estas fechas.")
	CuentasCortarNoEsTuya       = t("There is no token or session of yours with that identifier.", "No hay un token ni una sesión tuya con ese identificador.")
	CuentasCortarAccesos        = t("Access", "Accesos")
	CuentasCortarAccesosDe      = idioma.Nuevo1[string]("Access of @%s", "Accesos de @%s")

	CuentasCortarOrgTodo      = idioma.Nuevo1[string]("Remove all of @%s’s access", "Quitar todos los accesos de @%s")
	CuentasCortarOrgSeguro    = idioma.Nuevo2[string, string]("@%s’s tokens, sessions and applications will stop working in %s. It can’t be undone.", "Los tokens, sesiones y aplicaciones de @%s dejarán de entrar en %s. No se deshace.")
	CuentasCortarOrgHecho     = idioma.Nuevo2[int, string]("Accesses removed: %d, from @%s. Their browser sessions are still open.", "Accesos quitados: %d, los de @%s. Sus sesiones del navegador siguen abiertas.")
	CuentasCortarOrgNavegador = idioma.Nuevo1[string]("The browser sessions of @%s are not closed from here: only that account closes them, in Settings, Sessions. If they can’t, whoever runs the installation can deactivate the account.", "Las sesiones del navegador de @%s no se cierran desde aquí: solo las cierra esa cuenta, en Ajustes, Sesiones. Si no puede, quien administra la instalación puede desactivarla.")
	CuentasCortarOrgQueHizo   = idioma.Nuevo1[string]("What @%s did in the organization", "Qué ha hecho @%s en la organización")
)
