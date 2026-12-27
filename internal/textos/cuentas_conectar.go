package textos

import "jighub/internal/idioma"

// Sesiones y aparatos, el flujo de dispositivo que ve la persona y Ajustes → Máquinas (grupo CuentasConectar).
var (
	CuentasConectarNavegador  = t("Browser", "Navegador")
	CuentasConectarAplicacion = t("Application", "Aplicación")

	CuentasConectarNoExisteOCerrado = t("That doesn’t exist or was already closed.", "Eso no existe o ya estaba cerrado.")
	CuentasConectarTokenSinSesiones = t("This token doesn’t allow viewing or closing sessions: check it when creating the token or approving the terminal (account.sessions).",
		"Este token no deja ver ni cerrar sesiones: márcalo al crearlo o al aprobar la terminal (account.sessions).")
	CuentasConectarNingunaCuentaTuya = t("There’s no account of yours or agent you’re responsible for with that name.",
		"No hay ninguna cuenta tuya ni agente a tu cargo con ese nombre.")

	CuentasConectarCerrada     = t("Closed.", "Cerrada.")
	CuentasConectarCerradoLoDe = idioma.Nuevo2[string, string]("Closed access for @%s: %s.", "Cerrado lo de @%s: %s.")
	CuentasConectarAccesos     = idioma.NuevoPlural("%s item", "%s items", "%s acceso", "%s accesos")

	CuentasConectarAparatosTitulo = t("Machines, apps and tokens", "Máquinas, aplicaciones y tokens")
	CuentasConectarAparatosIntro  = t("Everything else that can act without signing in again, yours and your agents’. Runners are in",
		"Lo demás que puede actuar sin volver a entrar, tuyo y de tus agentes. Los ejecutores están en")
	CuentasConectarMaquinas       = t("Machines", "Máquinas")
	CuentasConectarMiraTambien    = t("See also your", "Mira también tus")
	CuentasConectarSecretosVista  = t("exposed secrets", "secretos a la vista")
	CuentasConectarNadaMasAbierto = t("Nothing else is open.", "No hay nada más abierto.")
	CuentasConectarCerrarTodoDe   = idioma.Nuevo1[string]("Close everything for @%s", "Cerrar todo lo de @%s")
	CuentasConectarCortarDelTodo  = idioma.Nuevo1[string]("Cut everything for @%s, runners and CI too", "Cortar todo lo de @%s, ejecutores y CI incluidos")
	CuentasConectarCaducada       = t("Expired", "Caducada")
	CuentasConectarYaNoActua      = t("can no longer act: sign in again", "ya no puede actuar: hay que volver a entrar")
	CuentasConectarSiNoSeUsa      = t("if unused", "si no se usa")
	CuentasConectarReemplazado    = t("Replaced", "Reemplazado")
	CuentasConectarDesde          = t("Added", "Desde")
	CuentasConectarSinUsar        = t("never used", "sin usar")
	CuentasConectarUltimoUso      = t("last used", "último uso")
	CuentasConectarVence          = t("expires", "vence")
	CuentasConectarEstaSesion     = t("This session", "Esta sesión")
	CuentasConectarCerrarDe       = idioma.Nuevo2[string, string]("Close %s for @%s", "Cerrar %s de @%s")
	CuentasConectarAprobadaPor    = idioma.Nuevo1[string]("approved by @%s", "aprobada por @%s")

	CuentasConectarDemasiadosCodigos = t("Too many codes that don’t exist. Wait 15 minutes before trying again.",
		"Demasiados códigos que no existen. Espera 15 minutos antes de volver a probar.")
	CuentasConectarDemasiadosConCuenta = idioma.Nuevo2[int32, string]("Too many codes that don’t exist: the maximum is %d every 15 minutes with your account. Try again in %s.",
		"Demasiados códigos que no existen: el máximo es de %d cada 15 minutos con tu cuenta. Vuelve a probar dentro de %s.")
	CuentasConectarDemasiadosConexion = idioma.Nuevo2[int32, string]("Too many codes that don’t exist: the maximum is %d every 15 minutes from your connection. Try again in %s.",
		"Demasiados códigos que no existen: el máximo es de %d cada 15 minutos desde tu conexión. Vuelve a probar dentro de %s.")
	CuentasConectarCodigoNoExiste     = t("That code doesn’t exist or has expired. Run the command again on the machine (jig login, jig runner login or jh entrar) and type the new code.", "Ese código no existe o ya venció. Repite la orden en la máquina (jig login, jig runner login o jh entrar) y escribe el código nuevo.")
	CuentasConectarCodigoOchoLetras   = t("The code is 8 letters, like BCDF-GHJK.", "El código son 8 letras, como BCDF-GHJK.")
	CuentasConectarRunnerEsTuyo       = t("A runner is yours, not an agent’s.", "Un runner es tuyo, no de un agente.")
	CuentasConectarTerminalComoTu     = t("The terminal program signs in as you. An agent uses its jh_agt_ token.", "El programa de terminal entra como tú. Un agente usa su token jh_agt_.")
	CuentasConectarNoRespondes        = t("You’re not responsible for that agent.", "No respondes por ese agente.")
	CuentasConectarAgenteSinProyectos = idioma.Nuevo1[string]("@%s has no access to any of those projects. Give them a role in the project (Settings → Who can → Access) and approve again.",
		"@%s no tiene acceso a ninguno de esos proyectos. Dale un rol en el proyecto (Ajustes → Quién puede → Acceso) y vuelve a aprobar.")
	CuentasConectarSeleccionNada       = t("With that selection the machine couldn’t do anything in any project: you have no role that allows it on the ones you selected. Select one of yours (to change someone else’s, fork it first).", "Con esa selección la máquina no podría hacer nada en ningún proyecto: en los que marcaste no tienes un rol que lo permita. Marca uno tuyo (para cambiar uno ajeno, derívalo antes).")
	CuentasConectarMarcaUnProyecto     = t("Select at least one project, or choose “All”.", "Marca al menos un proyecto, o elige «Todos».")
	CuentasConectarSoloProyectosQueVes = t("You can only give access to projects you can see.", "Solo puedes dar acceso a proyectos que tú puedes ver.")
	CuentasConectarSesionYaRevocada    = t("That session doesn’t exist or was already revoked.", "Esa sesión no existe o ya estaba revocada.")
	CuentasConectarAccesoCambio        = t("Your access changed while you were approving: try again.", "Tu acceso cambió mientras aprobabas: vuelve a intentarlo.")
	CuentasConectarCuentaInactiva      = t("the account is no longer active", "la cuenta ya no está activa")
	CuentasConectarResponsableSin      = t("the person responsible for that agent no longer has access", "quien responde por ese agente ya no tiene acceso")
	CuentasConectarAprobadorInactivo   = t("whoever approved the session is no longer active", "quien aprobó la sesión ya no está activo")
	CuentasConectarAprobadorNoResponde = t("whoever approved the session is no longer responsible for that agent", "quien aprobó la sesión ya no responde por ese agente")
	CuentasConectarSinAlcance          = t("couldn’t work out the scope", "no se pudo calcular el alcance")
	// Dice lo mismo que authz.TokenTooLongReason.
	CuentasConectarCredencialLarga = t("the organization or the project only allows credentials that last fewer days than this one: issue a shorter token or sign in again",
		"la organización o el proyecto admiten credenciales de menos días que esta: emite un token más corto o vuelve a iniciar la sesión")

	CuentasConectarConectar             = t("Connect", "Conectar")
	CuentasConectarConectarMaquina      = t("Connect a machine", "Conectar una máquina")
	CuentasConectarRegistrarRunner      = t("Register a runner", "Registrar un runner")
	CuentasConectarConectarTerminal     = t("Connect the terminal program", "Conectar el programa de terminal")
	CuentasConectarNoPudimosAtender     = t("We couldn’t handle the request", "No pudimos atender la petición")
	CuentasConectarFalloNuestro         = t("It’s our fault; check the server log.", "Es un fallo nuestro; mira el registro del servidor.")
	CuentasConectarNoPudimosProyectos   = t("We couldn’t read your projects", "No pudimos leer tus proyectos")
	CuentasConectarNoAprobo             = t("Not approved: select a project or choose “All”.", "No se aprobó: falta marcar un proyecto o elegir «Todos».")
	CuentasConectarNoRegistro           = t("Not registered: select at least one project.", "No se registró: falta marcar al menos un proyecto.")
	CuentasConectarEligeComo            = t("Choose who the machine acts for.", "Elige en nombre de quién actúa la máquina.")
	CuentasConectarMaquinaAprobada      = t("Machine approved", "Máquina aprobada")
	CuentasConectarPeticionRechazada    = t("Request rejected", "Petición rechazada")
	CuentasConectarMaquinasConectadas   = t("Connected machines", "Máquinas conectadas")
	CuentasConectarProyectosConRol      = t("All projects where they have a role", "Todos los proyectos en los que tiene un rol")
	CuentasConectarProyectosQueVe       = t("All projects they can see", "Todos los proyectos que puede ver")
	CuentasConectarProyectosYaNoExisten = t("Its projects no longer exist", "Sus proyectos ya no existen")
	CuentasConectarNoPudimosMaquinas    = t("We couldn’t read your machines", "No pudimos leer tus máquinas")
	CuentasConectarRunnerSinProyectos   = t("No projects: it gets no work", "Sin proyectos: no recibe trabajo")
	CuentasConectarRunnerNoRecibeDe     = idioma.Nuevo1[string]("It gets no work from %s. Open the runner to see why.", "No recibe trabajo de %s. Abre el runner para ver por qué.")
	CuentasConectarRunnerOtraOrg        = t("It doesn’t get its work: the project now belongs to a different organization from the runner.", "No recibe su trabajo: el proyecto ahora es de otra organización que el runner.")
	CuentasConectarRunnerFaltaConfirmar = t("It doesn’t get its work yet: it still has to be confirmed that the project and the runner have the same owner. This usually takes a minute; if it stays like this, tell whoever administers the installation.", "Todavía no recibe su trabajo: falta confirmar que el proyecto y el runner son del mismo dueño. Suele tardar un minuto; si sigue así, avisa a quien administra la instalación.")
	CuentasConectarSesionRevocada       = t("Session revoked. The token the machine already has is valid for 5 minutes at most.", "Sesión revocada. El token que la máquina ya tenga vale como mucho 5 minutos.")
	CuentasConectarNoPudimosRunner      = t("We couldn’t read the runner", "No pudimos leer el runner")
	CuentasConectarEligeProyecto        = t("Choose a project.", "Elige un proyecto.")
	CuentasConectarProyectoAsignado     = t("Project assigned. It gets it with its next token, within 5 minutes at most.", "Proyecto asignado. Lo recibe con su próximo token, en 5 minutos como mucho.")
	CuentasConectarProyectoQuitado      = t("Project removed. The token it already has is valid for 5 minutes at most.", "Proyecto quitado. El token que ya tiene vale como mucho 5 minutos.")
	CuentasConectarRunnerRevocado       = t("Runner revoked: its token is not renewed.", "Runner revocado: no se le renueva el token.")
	CuentasConectarJigdNoAcepta         = t("jigd no longer accepts its results.", "jigd ya no le acepta resultados.")
	CuentasConectarJigdNoCorta          = t("jigd doesn’t cut it off right away: it can keep requesting and delivering work until its token expires, 5 minutes at most.", "jigd no lo corta al momento: puede seguir pidiendo y entregando trabajo hasta que caduque su token, como mucho 5 minutos.")
	CuentasConectarJigdSinAviso         = t("jigd couldn’t be notified: it can keep requesting and delivering work until its token expires, 5 minutes at most.", "No se pudo avisar a jigd: puede seguir pidiendo y entregando trabajo hasta que caduque su token, como mucho 5 minutos.")
)

// CuentasConectarPermisos son los permisos de una sesión de máquina, por su clave (internal/authz).
var CuentasConectarPermisos = map[string]idioma.Texto{
	"project.read":               t("read", "leer"),
	"project.comment":            t("comment", "comentar"),
	"project.propose":            t("propose", "proponer"),
	"project.land":               t("land changes", "entrar cambios"),
	"project.approve":            t("approve zones", "aprobar zonas"),
	"project.visibility":         t("publish and change who can see", "publicar y cambiar quién ve"),
	"project.settings":           t("change settings", "ajustar"),
	"project.checks":             t("report CI", "reportar CI"),
	"project.rename":             t("rename", "renombrar"),
	"project.archive":            t("archive", "archivar"),
	"project.export":             t("export", "exportar"),
	"project.tasks.run":          t("run tasks", "lanzar tareas"),
	"project.deploy":             t("deployments", "despliegues"),
	"org.read":                   t("view the organization", "ver la organización"),
	"org.project.create":         t("create projects", "crear proyectos"),
	"issues.export":              t("export issues", "exportar issues"),
	"issues.import":              t("import issues", "importar issues"),
	"user.notifications":         t("notifications", "avisos"),
	"user.community":             t("star and follow", "destacar y seguir"),
	"org.collections":            t("collections", "colecciones"),
	"user.profile":               t("profile", "perfil"),
	"org.export":                 t("download the organization", "descargar la organización"),
	"org.announce":               t("organization announcements", "avisos de organización"),
	"org.teams":                  t("teams", "equipos"),
	"org.properties":             t("define properties", "definir propiedades"),
	"org.invites":                t("invite to organizations", "invitar a organizaciones"),
	"project.invites":            t("invite to projects", "invitar a proyectos"),
	"account.sessions":           t("sessions", "sesiones"),
	"user.blocks":                t("blocks", "bloqueos"),
	"user.notification_settings": t("notification settings", "ajustes de avisos"),
	"org.audit.read":             t("read the audit log", "leer la auditoría"),
	"org.security.read":          t("security status", "estado de seguridad"),
	"project.image":              t("project images", "imagen de proyectos"),
	"org.access.review":          t("remove unused access", "retirar accesos sin usar"),
	"org.defaults":               t("organization settings for its projects", "ajustes de organización para sus proyectos"),
	"project.leave":              t("leave projects", "salir de proyectos"),
	"org.leave":                  t("leave organizations", "salir de organizaciones"),
	"org.profile":                t("organization pages", "página de organizaciones"),
	"org.issue_types":            t("issue types", "tipos de issue"),
	"project.trunks":             t("trunks", "troncos"),
	"project.sections":           t("project sections", "secciones de proyectos"),
	"org.access.read":            t("view organization access", "ver accesos de organizaciones"),
	"project.access.read":        t("view project access", "ver accesos de proyectos"),
	"instance.manage":            t("administer the installation", "administrar la instalación"),
	"org.visibility":             t("organization visibility", "visibilidad de la organización"),
	"org.webhooks":               t("organization webhooks", "webhooks de organización"),
	"org.create":                 t("create organizations", "crear organizaciones"),
	"org.outside.remove":         t("remove outside collaborators", "quitar externos"),
	"org.freeze":                 t("organization-wide freeze windows", "congelaciones de toda la organización"),
}
