package textos

import (
	"context"
	"strings"

	"jighub/internal/idioma"
)

// ProyectoBaseAConTexto pone a err su texto en los dos idiomas sin cambiar su mensaje ni su cadena (errors.Is, errors.As).
func ProyectoBaseAConTexto(err error, t idioma.Texto) error { return &proyectoBaseAError{err, t} }

type proyectoBaseAError struct {
	err error
	t   idioma.Texto
}

func (e *proyectoBaseAError) Error() string       { return e.err.Error() }
func (e *proyectoBaseAError) Unwrap() error       { return e.err }
func (e *proyectoBaseAError) Texto() idioma.Texto { return e.t }

// Análisis de contenido, registros y guardia de dirección.
var (
	ProyectoBaseAAjenoNoAnalizado = t("could not be analyzed", "no se pudo analizar")
	ProyectoBaseAAnsiRegistro     = t("could not analyze the log", "no se pudo analizar el registro")
	ProyectoBaseAAnfitrion        = idioma.Nuevo1[string]("421: this server answers at %s", "421: este servidor atiende en %s")
)

// Envío de la auditoría: lo que se guarda como fallo de un destino.
var (
	ProyectoBaseAAudHintAcceso    = t(": that key can't write to the bucket", ": esa clave no puede escribir en el cubo")
	ProyectoBaseAAudHintClave     = t(": the access key doesn't exist or was revoked", ": la clave de acceso no existe o se revocó")
	ProyectoBaseAAudHintCubo      = t(": the bucket doesn't exist", ": el cubo no existe")
	ProyectoBaseAAudHintReloj     = t(": the jighub server's clock is off", ": el reloj del servidor de jighub va desfasado")
	ProyectoBaseAAudHintSecreta   = t(": the secret key doesn't match", ": la clave secreta no coincide")
	ProyectoBaseAAudNoPreparado   = t("The delivery couldn't be prepared. It will be retried.", "No se pudo preparar el envío. Se vuelve a intentar.")
	ProyectoBaseAAudFallando      = t("Failing for more than 24 hours. Last error: ", "Lleva más de 24 horas fallando. Último error: ")
	ProyectoBaseAAudDirNoAdmitida = t("The address is no longer allowed on this installation.", "La dirección ya no se permite en esta instalación.")
	ProyectoBaseAAudClaveNoLeida  = t("The saved key couldn't be read: enter it again.", "No se pudo leer la clave guardada: vuelve a escribirla.")
	ProyectoBaseAAudCuboNoValido  = t("The bucket address isn't valid.", "La dirección del cubo no es válida.")
	ProyectoBaseAAudDirNoValida   = t("The address isn't valid.", "La dirección no es válida.")
	ProyectoBaseAAudTokenNoLeido  = t("The saved token couldn't be read: enter it again.", "No se pudo leer el token guardado: vuelve a escribirlo.")
	ProyectoBaseAAudYaNoExiste    = t("The destination answered 410 (it no longer exists).", "El destino respondió 410 (ya no existe).")
	ProyectoBaseAAudRespondio     = idioma.Nuevo1[string]("answered %s", "respondió %s")
	ProyectoBaseAAudSinRedirigir  = t(" (redirects aren't followed)", " (no se siguen redirecciones)")
	ProyectoBaseAAudPrueba        = t("The test didn't arrive: ", "La prueba no llegó: ")
	ProyectoBaseAAudPruebasTope   = idioma.Nuevo1[int]("the limit is %d tests per minute and destination: wait a moment", "son %d pruebas por minuto y destino: espera un momento")
)

// Envío de la auditoría: lo que se contesta al crear o cambiar un destino.
var (
	ProyectoBaseAAudNoExiste        = t("That destination doesn't exist.", "Ese destino no existe.")
	ProyectoBaseAAudNombre          = t("Give it a name of 1 to 80 characters.", "Ponle un nombre de 1 a 80 caracteres.")
	ProyectoBaseAAudDirHTTPS        = t("The address must be public https, with no username or password.", "La dirección debe ser https y pública, sin usuario ni contraseña.")
	ProyectoBaseAAudDirSinParams    = t("The address can't have parameters (?) or a fragment (#): keys go in their own field.", "La dirección no puede llevar parámetros (?) ni ancla (#): las claves van en su campo.")
	ProyectoBaseAAudClavesASCII     = t("Keys can't contain spaces, line breaks or non-ASCII characters.", "Las claves no pueden llevar espacios, saltos de línea ni caracteres fuera de ASCII.")
	ProyectoBaseAAudFormato         = t("Choose a format: JSON Lines, Splunk or Datadog.", "Elige un formato: JSON por líneas, Splunk o Datadog.")
	ProyectoBaseAAudPuntoAcceso     = t("The endpoint is just the server, with no path: the bucket and prefix have their own fields.", "El punto de acceso es solo el servidor, sin ruta: el cubo y el prefijo tienen su campo.")
	ProyectoBaseAAudNombreCubo      = t("That bucket name isn't valid: 3 to 63 lowercase letters, numbers, dots or hyphens.", "Ese nombre de cubo no vale: de 3 a 63 minúsculas, números, puntos o guiones.")
	ProyectoBaseAAudRegion          = t("That region isn't valid.", "Esa región no vale.")
	ProyectoBaseAAudPrefijo         = t("The prefix allows letters, numbers, dot, hyphen, underscore and /, without starting with / or containing “..”.", "El prefijo admite letras, números, punto, guion, guion bajo y /, sin empezar por / ni llevar «..».")
	ProyectoBaseAAudIDClave         = t("Enter the access key ID.", "Escribe el identificador de la clave de acceso.")
	ProyectoBaseAAudTipo            = t("Choose the destination type: HTTPS or S3 bucket.", "Elige el tipo de destino: HTTPS o cubo S3.")
	ProyectoBaseAAudMaximo          = idioma.Nuevo1[int]("There are already %d destinations, which is the maximum. Remove one to add another.", "Ya hay %d destinos, que es el máximo. Quita uno para añadir otro.")
	ProyectoBaseAAudFaltaToken      = t("That format needs the token the receiver gives you.", "Ese formato necesita el token que da el receptor.")
	ProyectoBaseAAudFaltaSecreta    = t("Enter the bucket's secret key.", "Escribe la clave secreta del cubo.")
	ProyectoBaseAAudOtraVezClave    = t("Enter the secret key again: the endpoint, bucket or access key changed.", "Vuelve a escribir la clave secreta: cambió el punto de acceso, el cubo o la clave de acceso.")
	ProyectoBaseAAudOtraVezToken    = t("Enter the token again (or choose to remove it): the address changed.", "Vuelve a escribir el token (o marca que se quite): cambió la dirección.")
	ProyectoBaseAAudSinFirmaEnCubos = t("An S3 bucket doesn't use a signing key.", "Un cubo S3 no usa clave de firma.")
)

// Copiar ajustes: nombre de cada ajuste.
var (
	ProyectoBaseACopEtiquetas      = t("Issue labels", "Etiquetas de issue")
	ProyectoBaseACopSecciones      = t("Sections turned on and off", "Secciones encendidas y apagadas")
	ProyectoBaseACopReferencias    = t("Autolinks", "Referencias automáticas")
	ProyectoBaseACopPropiedades    = t("Property values", "Valores de las propiedades")
	ProyectoBaseACopParticipacion  = t("Open limits and task claiming", "Topes de abiertos y apartar tareas")
	ProyectoBaseACopCategorias     = t("Discussion categories", "Categorías de discusión")
	ProyectoBaseACopHitos          = t("Open milestones", "Hitos abiertos")
	ProyectoBaseACopRevisiones     = t("Proposal review rules", "Reglas de revisión de propuestas")
	ProyectoBaseACopAutomatizacion = t("Automations without people", "Automatizaciones sin personas")
	ProyectoBaseACopColaTopes      = t("Agent queue: time limit and caps", "Cola de agentes: plazo y topes")
	ProyectoBaseACopColaChoque     = t("Agent queue: what to do when only clashing work is left", "Cola de agentes: qué hacer si solo queda lo que choca")
	ProyectoBaseACopPreguntas      = t("Agent questions: time limit and caps", "Preguntas de los agentes: plazo y topes")
	ProyectoBaseACopAtascos        = t("Stuck alerts: thresholds", "Alertas de atasco: umbrales")
)

// Copiar ajustes: cuentas, rechazos y avisos.
var (
	ProyectoBaseACopPorCopiar      = idioma.Nuevo1[int]("to copy %d", "por copiar %d")
	ProyectoBaseACopCopiados       = idioma.Nuevo1[int]("copied %d", "copiados %d")
	ProyectoBaseACopDejados        = idioma.Nuevo1[int]("left %d", "dejados %d")
	ProyectoBaseACopFallidos       = idioma.Nuevo1[int]("failed %d", "fallidos %d")
	ProyectoBaseACopSinProyecto    = t("That project doesn't exist or you don't have access.", "No existe ese proyecto o no tienes acceso.")
	ProyectoBaseACopSinOrg         = t("That organization doesn't exist or you don't have access.", "No existe esa organización o no tienes acceso.")
	ProyectoBaseACopAgenteToken    = t("An agent can copy settings only with a token that has the settings permission.", "Un agente copia ajustes solo con un token que lleve el permiso de ajustes.")
	ProyectoBaseACopNadaCopiado    = idioma.Nuevo1[string]("Nothing was copied: in %s the token needs the settings permission, and both the agent and the person responsible for it must be able to change that project's settings.", "No se ha copiado nada: en %s hace falta que el token lleve el permiso de ajustes y que el agente y quien responde por él puedan ajustar ese proyecto.")
	ProyectoBaseACopOrigenEnDuda   = t("The source project still needs a decision about which jig project it is.", "En el proyecto de origen falta decidir qué proyecto de jig es.")
	ProyectoBaseACopMuchasEtiq     = idioma.Nuevo2[int, int]("The source has %d labels; at most %d can be copied.", "El origen tiene %d etiquetas; se copian como mucho %d.")
	ProyectoBaseACopSinEtiquetas   = t("The source has no labels.", "El origen no tiene etiquetas.")
	ProyectoBaseACopVerReferencias = idioma.Nuevo1[string]("Only those who manage the project can see its autolinks, and you don't manage %s.", "Las referencias automáticas solo las ve quien administra el proyecto, y no administras %s.")
	ProyectoBaseACopSinReferencias = t("The source has no autolinks.", "El origen no tiene referencias automáticas.")
	ProyectoBaseACopSinValores     = t("The source has no property values.", "El origen no tiene valores de propiedades.")
	ProyectoBaseACopSinComunidad   = t("The community features aren't available.", "La capa de comunidad no está disponible.")
	ProyectoBaseACopNoEsAjuste     = idioma.Nuevo1[string]("“%s” isn't a setting that can be copied.", "«%s» no es un ajuste que se pueda copiar.")
	ProyectoBaseACopEligeQue       = t("Choose at least one thing to copy.", "Elige al menos qué copiar.")
	ProyectoBaseACopEligeDestino   = t("Choose at least one target project.", "Elige al menos un proyecto de destino.")
	ProyectoBaseACopMuchosDestinos = idioma.Nuevo2[int, int]("At most %d projects at a time; you chose %d. Repeat with the rest.", "Como mucho %d proyectos a la vez; elegiste %d. Repite con el resto.")
	ProyectoBaseACopSinSecciones   = t("Turned-on and turned-off sections aren't copied for an agent whose token doesn't have project.sections (set when the token is created).", "Las secciones encendidas y apagadas no se copian para un agente cuyo token no lleve project.sections (se marca al crearlo).")
	ProyectoBaseACopTopesPersonas  = t("Open limits and task claiming are set by people: they aren't copied for an agent.", "Los topes de abiertos y apartar tareas los ponen personas: no se copian para un agente.")
	ProyectoBaseACopEnjambreWeb    = t("Swarm settings are copied by a person on the web: they aren't copied for an agent or with a token.", "Los ajustes del enjambre los copia una persona en la web: no se copian para un agente ni con un token.")
	ProyectoBaseACopEsElOrigen     = t("This is the source project.", "Es el proyecto de origen.")
	ProyectoBaseACopNoAdministras  = t("You don't manage this project: you need the maintainer role.", "No administras este proyecto: hace falta el rol de mantenedor.")
	ProyectoBaseACopArchivado      = t("It's archived: read-only.", "Está archivado: es de solo lectura.")
	ProyectoBaseACopDestinoEnDuda  = t("It still needs a decision about which jig project it is: open its page.", "Falta decidir qué proyecto de jig es: entra en su página.")
	ProyectoBaseACopSeVeMas        = t("More people can see it than the source: the names and descriptions copied (labels, categories, milestones) and the autolink addresses will be visible here.", "Lo ve más gente que el origen: los nombres y descripciones que se copien (etiquetas, categorías, hitos) y las direcciones de las referencias se verán aquí.")
	ProyectoBaseACopFalloAl        = idioma.Nuevo1[string]("Internal failure while %s. Check it before trying again.", "Fallo interno al %s. Compruébalo antes de repetirlo.")
)

// Copiar ajustes: lo que se estaba haciendo cuando falló (va detrás de ProyectoBaseACopFalloAl).
var (
	ProyectoBaseACopAlLeerProyecto    = t("reading the project", "leer el proyecto")
	ProyectoBaseACopAlCambiarlo       = t("changing it", "cambiarlo")
	ProyectoBaseACopAlLeerEtiquetas   = t("reading the labels", "leer las etiquetas")
	ProyectoBaseACopAlMirarSeccion    = t("checking what the section holds", "mirar qué guarda la sección")
	ProyectoBaseACopAlCambiarSecc     = t("changing the sections", "cambiar las secciones")
	ProyectoBaseACopAlLeerReferencias = t("reading the autolinks", "leer las referencias")
	ProyectoBaseACopAlLeerPropiedades = t("reading the properties", "leer las propiedades")
	ProyectoBaseACopAlPonerPropied    = t("setting the properties", "poner las propiedades")
	ProyectoBaseACopAlLeerTopes       = t("reading the limits", "leer los topes")
	ProyectoBaseACopAlLeerAjustes     = t("reading the settings", "leer los ajustes")
	ProyectoBaseACopAlLeerCuenta      = t("reading the account", "leer la cuenta")
	ProyectoBaseACopAlLeerCategorias  = t("reading the categories", "leer las categorías")
	ProyectoBaseACopAlLeerHitos       = t("reading the milestones", "leer los hitos")
	ProyectoBaseACopAlMirarBloqueos   = t("checking the blocks", "comprobar los bloqueos")
	ProyectoBaseACopAlLeerReglas      = t("reading the rules", "leer las reglas")
	ProyectoBaseACopAlGuardarReglas   = t("saving the rules", "guardar las reglas")
	ProyectoBaseACopAlComprobarla     = t("checking it", "comprobarla")
	ProyectoBaseACopAlGuardarlo       = t("saving it", "guardarlo")
	ProyectoBaseACopAlLeerSusAjustes  = t("reading its settings", "leer sus ajustes")
	ProyectoBaseACopAlLeerUmbrales    = t("reading the thresholds", "leer los umbrales")
)

// Copiar ajustes: con qué empieza la línea de un fallo.
var (
	ProyectoBaseACopDeEtiquetas     = t("Labels", "Etiquetas")
	ProyectoBaseACopDeSecciones     = t("Sections", "Secciones")
	ProyectoBaseACopDeReferencias   = t("Autolinks", "Referencias automáticas")
	ProyectoBaseACopDePropiedades   = t("Properties", "Propiedades")
	ProyectoBaseACopDeTopes         = t("Open limits", "Topes de abiertos")
	ProyectoBaseACopDeApartar       = t("Task claiming", "Apartar tareas")
	ProyectoBaseACopDeParticipacion = t("Participation", "Participación")
	ProyectoBaseACopDeCategorias    = t("Categories", "Categorías")
	ProyectoBaseACopDeHitos         = t("Milestones", "Hitos")
	ProyectoBaseACopDeRevision      = t("Review", "Revisión")
	ProyectoBaseACopDeAutomatiz     = t("Automations", "Automatizaciones")
	ProyectoBaseACopDeCola          = t("Agent queue", "Cola de agentes")
	ProyectoBaseACopDePreguntas     = t("Questions", "Preguntas")
	ProyectoBaseACopDeAtascos       = t("Stuck alerts", "Alertas de atasco")
)

// Copiar ajustes: cada cambio.
var (
	ProyectoBaseACopColor            = idioma.Nuevo2[string, string]("color #%s → #%s", "color #%s → #%s")
	ProyectoBaseACopDescripcion      = idioma.Nuevo2[string, string]("description “%s” → “%s”", "descripción «%s» → «%s»")
	ProyectoBaseACopEtiqNueva        = idioma.Nuevo2[string, string]("Label “%s”: new, color #%s", "Etiqueta «%s»: nueva, color #%s")
	ProyectoBaseACopEtiqDeOrg        = idioma.Nuevo2[string, int]("Label “%s”: it comes from the organization and is used %d times here; a project label would split it from what's already labeled.", "Etiqueta «%s»: es la de la organización y aquí está puesta %d veces; una propia la separaría de lo ya etiquetado.")
	ProyectoBaseACopEtiqPropia       = idioma.Nuevo2[string, string]("Label “%s”: a project label replaces the organization's (%s)", "Etiqueta «%s»: propia del proyecto en lugar de la de la organización (%s)")
	ProyectoBaseACopEtiqCambia       = idioma.Nuevo2[string, string]("Label “%s”: %s", "Etiqueta «%s»: %s")
	ProyectoBaseACopSeccionesPoder   = t("Sections: to change them here, both the agent and the person responsible for it must be allowed.", "Secciones: para cambiarlas aquí, el agente y quien responde por él han de poder.")
	ProyectoBaseACopSeccionIssues    = t("Issues", "Issues")
	ProyectoBaseACopSeccionWiki      = t("Wiki", "Wiki")
	ProyectoBaseACopSeccionDiscus    = t("Discussions", "Discusiones")
	ProyectoBaseACopSeApaga          = idioma.Nuevo1[string]("%s section: turned off (nothing is deleted)", "Sección %s: se apaga (no se borra nada)")
	ProyectoBaseACopSigueSinAviso    = idioma.Nuevo1[string]("%s section: stays off. Turning it on wasn't announced (if something changed since the preview, check again what would change).", "Sección %s: sigue apagada. Encenderla no estaba avisado (si algo cambió desde la vista previa, vuelve a ver qué cambia).")
	ProyectoBaseACopSigueConCosas    = idioma.Nuevo1[string]("%s section: stays off. It has saved content, and only a person can turn it on.", "Sección %s: sigue apagada. Tiene contenido guardado y encenderla la pide una persona.")
	ProyectoBaseACopSeEnciende       = idioma.Nuevo1[string]("%s section: turned on", "Sección %s: se enciende")
	ProyectoBaseACopSoloLectura      = idioma.Nuevo1[string]("%s section: becomes read-only", "Sección %s: queda en solo lectura")
	ProyectoBaseACopVuelveAEscribir  = idioma.Nuevo1[string]("%s section: accepts writing again", "Sección %s: vuelve a admitir escritura")
	ProyectoBaseACopRefNoCabe        = idioma.Nuevo2[string, int]("Autolink %s: no room, the project already has %d, which is the maximum.", "Referencia %s: no cabe, el proyecto ya tiene %d, que son el máximo.")
	ProyectoBaseACopRefNueva         = idioma.Nuevo2[string, string]("Autolink %s: new, pointing to %s", "Referencia %s: nueva, hacia %s")
	ProyectoBaseACopRefCambia        = idioma.Nuevo3[string, string, string]("Autolink %s: changes from %s to %s", "Referencia %s: cambia de %s a %s")
	ProyectoBaseACopRefPerdida       = idioma.Nuevo1[string]("The existing one (%s) was removed and neither could be added: add it in the project settings.", "Se quitó la que había (%s) y no se pudo poner ninguna: añádela en los ajustes del proyecto.")
	ProyectoBaseACopPropNueva        = idioma.Nuevo2[string, string]("Property “%s”: “%s”", "Propiedad «%s»: «%s»")
	ProyectoBaseACopPropCambia       = idioma.Nuevo3[string, string, string]("Property “%s”: “%s” → “%s”", "Propiedad «%s»: «%s» → «%s»")
	ProyectoBaseACopSinTope          = t("no limit", "sin tope")
	ProyectoBaseACopTopesAbiertos    = idioma.Nuevo3[string, string, string]("Open limits: issues %s, proposals %s, discussions %s", "Topes de abiertos: issues %s, propuestas %s, discusiones %s")
	ProyectoBaseACopApartarApagado   = t("Task claiming: turned off (nothing is deleted)", "Apartar tareas: se apaga (no se borra nada)")
	ProyectoBaseACopApartarEncendido = idioma.Nuevo2[int, int]("Task claiming: on, %d days and %d at a time per person", "Apartar tareas: encendido, %d días y %d a la vez por persona")
)

// Copiar ajustes: categorías, hitos, reglas de revisión y automatizaciones.
var (
	ProyectoBaseACopDiscApagadasAlla = t("The source has discussions turned off: no categories are copied.", "El origen tiene las discusiones apagadas: no se copian categorías.")
	ProyectoBaseACopSinIssues        = t("Issues aren't available.", "Los issues no están disponibles.")
	ProyectoBaseACopIssuesApagados   = t("The source has issues turned off: no milestones are copied.", "El origen tiene los issues apagados: no se copian hitos.")
	ProyectoBaseACopMuchosHitos      = idioma.Nuevo2[int, int]("The source has %d open milestones; at most %d can be copied.", "El origen tiene %d hitos abiertos; se copian como mucho %d.")
	ProyectoBaseACopSinHitos         = t("The source has no open milestones.", "El origen no tiene hitos abiertos.")
	ProyectoBaseACopSinPropuestas    = t("Proposals aren't available.", "Las propuestas no están disponibles.")
	ProyectoBaseACopVerRevisiones    = idioma.Nuevo1[string]("Only those who manage the project can see its review rules, and you don't manage %s.", "Las reglas de revisión solo las ve quien administra el proyecto, y no administras %s.")
	ProyectoBaseACopSinAutomatiz     = t("Automations aren't available.", "Las automatizaciones no están disponibles.")
	ProyectoBaseACopVerAutomatiz     = idioma.Nuevo1[string]("Only those who manage the project can see its automations, and you don't manage %s.", "Las automatizaciones solo las ve quien administra el proyecto, y no administras %s.")
	ProyectoBaseACopAutoApagadas     = idioma.Nuevo1[int]("Source automations that are off and aren't copied: %d.", "Automatizaciones del origen que están apagadas y no se copian: %d.")
	ProyectoBaseACopAutoPersonas     = idioma.Nuevo1[int]("Automations that assign people and aren't copied: %d. Create them in each project.", "Automatizaciones que asignan personas y no se copian: %d. Créalas en cada proyecto.")
	ProyectoBaseACopAutoRotas        = idioma.Nuevo1[int]("Automations that point to something that no longer exists: %d. They aren't copied.", "Automatizaciones que apuntan a algo que ya no existe: %d. No se copian.")
	ProyectoBaseACopOrigenSinAuto    = t("The source has no automations.", "El origen no tiene automatizaciones.")
	ProyectoBaseACopCatApagadas      = t("Categories: discussions are turned off here.", "Categorías: las discusiones están apagadas aquí.")
	ProyectoBaseACopCatYaHay         = idioma.Nuevo1[string]("Category “%s”: there's already one with that name here; it stays as it is.", "Categoría «%s»: aquí ya hay una con ese nombre; se queda como está.")
	ProyectoBaseACopCatNoCabe        = idioma.Nuevo2[string, int]("Category “%s”: no room, a project allows %d.", "Categoría «%s»: no cabe, un proyecto admite %d.")
	ProyectoBaseACopCatNueva         = idioma.Nuevo1[string]("Category “%s”: new", "Categoría «%s»: nueva")
	ProyectoBaseACopHitosApagados    = t("Milestones: issues are turned off here.", "Hitos: los issues están apagados aquí.")
	ProyectoBaseACopHitosSinPermiso  = t("Milestones: you can't create them here (project.land).", "Hitos: aquí no puedes crearlos (project.land).")
	ProyectoBaseACopHitoNuevo        = idioma.Nuevo1[string]("Milestone “%s”: new", "Hito «%s»: nuevo")
	ProyectoBaseACopHitoSinFecha     = t(" (no date: the source's date has passed)", " (sin fecha: la del origen ya pasó)")
	ProyectoBaseACopHitoPara         = idioma.Nuevo1[string](", due %s", ", para el %s")
	ProyectoBaseACopHitoYaHay        = idioma.Nuevo1[string]("Milestone “%s”: there's already one with that title here; it stays as it is.", "Hito «%s»: aquí ya hay uno con ese título; se queda como está.")
	ProyectoBaseACopRevBloqueado     = t("Review: your account is blocked in this project.", "Revisión: tu cuenta está bloqueada en este proyecto.")
	ProyectoBaseACopRevPersona       = idioma.Nuevo1[string]("Review: %s is set by a person.", "Revisión: %s lo pone una persona.")
	ProyectoBaseACopRevObligatoria   = t("Review: approval is required to merge", "Revisión: se pide visto bueno para unir")
	ProyectoBaseACopRevCae           = t("Review: a new version dismisses approvals", "Revisión: el visto bueno cae al entrar una versión nueva")
	ProyectoBaseACopRevCuantos       = idioma.Nuevo2[int, int]("Review: approvals needed to merge, from %d to %d", "Revisión: vistos buenos para unir, de %d a %d")
	ProyectoBaseACopPedirResp        = t("asking the owners for review", "pedir revisión a los responsables")
	ProyectoBaseACopRevResponsables  = t("Review: the owners of each path are asked", "Revisión: se pide a los responsables de cada ruta")
	ProyectoBaseACopRevNoRelaja      = t("Review: this project requires more than the source; nothing is relaxed.", "Revisión: aquí se pide más que en el origen; no se relaja.")
	ProyectoBaseACopRevResueltas     = t("Review: no merging with unresolved conversations", "Revisión: no se une con conversaciones sin resolver")
	ProyectoBaseACopRevYaEtiquetas   = t("Review: there are already path label rules here; they stay.", "Revisión: aquí ya hay reglas de etiquetas por ruta; se quedan.")
	ProyectoBaseACopEtiquetasRuta    = t("path labels", "las etiquetas por ruta")
	ProyectoBaseACopRevEtiquetas     = t("Review: automatic labels by path, from the source", "Revisión: etiquetas automáticas por ruta, las del origen")
	ProyectoBaseACopRevYaRecuerda    = idioma.Nuevo1[int]("Review: reminders already go out here after %d days; that stays.", "Revisión: aquí ya se recuerda a los %d días; se queda.")
	ProyectoBaseACopRecordatorio     = t("the reviewer reminder", "el recordatorio a quien revisa")
	ProyectoBaseACopRevRecordar      = idioma.Nuevo1[int]("Review: remind reviewers after %d days", "Revisión: recordar a quien revisa a los %d días")
	ProyectoBaseACopRevYaCierra      = t("Review: closing inactive proposals is already set up here; it stays.", "Revisión: el cierre de propuestas sin movimiento ya está configurado aquí; se queda.")
	ProyectoBaseACopCierre           = t("closing inactive proposals", "el cierre de propuestas sin movimiento")
	ProyectoBaseACopRevNoCierra      = t("Review: inactive proposals aren't closed automatically", "Revisión: las propuestas sin movimiento no se cierran solas")
	ProyectoBaseACopRevCierra        = idioma.Nuevo2[int, int]("Review: inactive proposals are flagged after %d days and closed %d days later", "Revisión: aviso a las propuestas sin movimiento a los %d días y cierre %d después")
	ProyectoBaseACopAutomatizacionEs = idioma.Nuevo2[string, string]("Automation: when %s, %s", "Automatización: cuando %s, %s")
	ProyectoBaseACopAutoSinEtiqueta  = idioma.Nuevo2[string, string]("%s. The label “%s” doesn't exist here: copy the labels too.", "%s. Aquí no existe la etiqueta «%s»: copia también las etiquetas.")
	ProyectoBaseACopAutoNoCabe       = idioma.Nuevo2[string, int]("%s. No room: a project allows %d.", "%s. No cabe: un proyecto admite %d.")
)

// Copiar ajustes del enjambre.
var (
	ProyectoBaseACopEnjPersona      = t("Swarm settings are copied by a person, not by an agent or a token.", "Los ajustes del enjambre los copia una persona, no un agente ni un token.")
	ProyectoBaseACopEnjNoEs         = idioma.Nuevo1[string]("“%s” isn't a swarm setting.", "«%s» no es un ajuste del enjambre.")
	ProyectoBaseACopEnjOrigen       = t("Choose the project to copy from.", "Elige el proyecto del que copiar.")
	ProyectoBaseACopEnjMiembros     = idioma.Nuevo1[string]("Only members can see swarm settings, and you aren't a member of %s.", "Los ajustes del enjambre solo los ven los miembros, y no eres miembro de %s.")
	ProyectoBaseACopEnjSinCola      = t("The queue and questions aren't available.", "La cola y las preguntas no están disponibles.")
	ProyectoBaseACopColaHoras       = t("Queue, hours an agent's claim lasts", "Cola, horas que dura lo que toma un agente")
	ProyectoBaseACopColaPorAgente   = t("Queue, claimed at once by one agent", "Cola, tomados a la vez por un agente")
	ProyectoBaseACopColaPorResp     = t("Queue, claimed at once per responsible person", "Cola, tomados a la vez por responsable")
	ProyectoBaseACopColaEnProyecto  = t("Queue, claimed at once in the project", "Cola, tomados a la vez en el proyecto")
	ProyectoBaseACopColaCaben       = t("Queue, issues it can hold", "Cola, issues que caben")
	ProyectoBaseACopColaIntentos    = t("Queue, attempts before waiting for a person", "Cola, intentos antes de esperar a una persona")
	ProyectoBaseACopColaEsperar     = t("wait until it's free", "esperar a que se libere")
	ProyectoBaseACopColaRepartir    = t("hand it out and say who's there", "repartirlo diciendo quién está")
	ProyectoBaseACopColaSiChoca     = idioma.Nuevo2[string, string]("Queue, when the only work left shares folders with someone: %s → %s", "Cola, si solo queda lo que comparte carpetas con alguien: %s → %s")
	ProyectoBaseACopPregHoras       = t("Questions, hours one waits before expiring", "Preguntas, horas que espera antes de caducar")
	ProyectoBaseACopPregPorAgente   = t("Questions, waiting at once from one agent", "Preguntas, esperando a la vez de un agente")
	ProyectoBaseACopPregPorResp     = t("Questions, waiting at once per responsible person", "Preguntas, esperando a la vez por responsable")
	ProyectoBaseACopPregEnProyecto  = t("Questions, waiting at once in the project", "Preguntas, esperando a la vez en el proyecto")
	ProyectoBaseACopPregPorDia      = t("Questions, in 24 hours per responsible person", "Preguntas, en 24 horas por responsable")
	ProyectoBaseACopAlertaSinEntrar = t("Alerts, minutes with nothing landing", "Alertas, minutos sin que entre nada")
	ProyectoBaseACopAlertaRojo      = t("Alerts, minutes with the trunk red", "Alertas, minutos con el tronco en rojo")
	ProyectoBaseACopAlertaRevertido = t("Alerts, percentage reverted in the last hour", "Alertas, porcentaje revertido en la última hora")
	ProyectoBaseACopAlertaSeguidas  = t("Alerts, times in a row a file clashes or an issue fails", "Alertas, veces seguidas que choca un archivo o falla un issue")
	ProyectoBaseACopAlertaRunner    = t("Alerts, minutes a task waits for a machine", "Alertas, minutos de una tarea esperando máquina")
	ProyectoBaseACopAlertaApagada   = t("off", "apagada")
)

// Código del servidor en palabras.
var (
	ProyectoBaseAAlHacerPublico = t("Making it public means everyone can see and download all of it, history included, with no exceptions.", "Al hacerlo público se verá y se podrá descargar todo, historia incluida, sin excepciones.")
	ProyectoBaseAVolvio         = idioma.Nuevo2[uint64, uint64]("reverted in @%d, but @%d brings part of it back", "se revirtió en @%d, pero @%d vuelve a traer parte")

	ProyectoBaseAIncVarios          = t("more than one change breaks the tests", "más de un cambio rompe las pruebas")
	ProyectoBaseAIncInteraccion     = t("two changes that pass on their own fail together", "dos cambios que pasan por separado fallan juntos")
	ProyectoBaseAIncSinVerde        = t("there's no green to compare with yet", "todavía no hay un verde con el que comparar")
	ProyectoBaseAIncSinCorridas     = t("the search ran out of runs", "se agotaron las corridas de la búsqueda")
	ProyectoBaseAIncChoca           = t("the culprit can't be undone without clashing with later changes", "el culpable no se puede deshacer sin chocar con cambios posteriores")
	ProyectoBaseAIncNoRevertible    = t("the culprit can't be reverted", "el culpable no se puede revertir")
	ProyectoBaseAIncNoSeRepite      = t("the failure didn't happen again with the culprit", "el fallo no se repitió con el culpable")
	ProyectoBaseAIncTroncoRapido    = t("the trunk was moving too fast to revert", "el tronco avanzaba demasiado rápido para revertir")
	ProyectoBaseAIncSinAutoRevertir = t("automatic revert is turned off", "la reversión automática está apagada")
	ProyectoBaseAIncCongelado       = t("the trunk is frozen, so undoing the change waits for a person", "el tronco está congelado y deshacer el cambio espera a una persona")
	ProyectoBaseAIncPruebas         = t("the tests failed", "las pruebas fallaron")
	ProyectoBaseAIncSinSenal        = t("there's no reliable sign of who broke it", "sin señal fiable de quién lo rompió")

	ProyectoBaseAUnidaPor = t("merged by @", "unida por @")
	ProyectoBaseACon      = t("with @", "con @")
)

// ProyectoBaseAAparte es firmado.Otros.Aparte en el idioma de ctx: quién unió el cambio y quién más aportó. firmado no puede
// traducirlo (jh lo importa y va sin dependencias).
func ProyectoBaseAAparte(ctx context.Context, mergedBy string, with, suggesterApproved []string) string {
	var parts []string
	if mergedBy != "" {
		parts = append(parts, ProyectoBaseAUnidaPor.T(ctx)+mergedBy)
	}
	if len(with) > 0 {
		parts = append(parts, ProyectoBaseACon.T(ctx)+strings.Join(with, ", @"))
	}
	for _, who := range suggesterApproved {
		parts = append(parts, RevisionTroncoAprobadoPorQuienSugirio.T(ctx, "@"+who))
	}
	return strings.Join(parts, " · ")
}

// Espacio.
var (
	ProyectoBaseAEspSinMedir     = t("couldn't check the space because jig isn't responding; try again in a moment", "no se pudo comprobar el espacio porque jig no responde; inténtalo de nuevo en un momento")
	ProyectoBaseAEspInstalacion  = t("There's no room left on the server for this. It isn't your account and nothing of yours is touched: you can still read, download and delete. Try again later or tell whoever manages the installation.", "No queda sitio en el servidor para esto. No es por tu cuenta y lo tuyo no se toca: se puede leer, descargar y borrar. Vuelve a probar más tarde o avisa a quien administra la instalación.")
	ProyectoBaseAEspSubidasRegla = t("What you upload counts toward the project's space while it's on the server. A rejected change can take up space until the next cleanup.", "Lo que se sube cuenta en el espacio del proyecto mientras está en el servidor. Un cambio rechazado puede ocuparlo hasta la siguiente limpieza.")
	ProyectoBaseAEspSubidasNota  = idioma.Nuevo1[string]("Of the space used, %s are uploads that haven't landed yet.", "De lo que ocupa, %s son subidas que todavía no entraron.")
	ProyectoBaseAEspSinEspacio   = idioma.Nuevo2[string, string]("No space left: this project's owner is using %s of %s", "No queda espacio: el dueño de este proyecto ocupa %s de %s")
	ProyectoBaseAEspNecesita     = idioma.Nuevo1[string](" and this needs about %s", " y esto necesita unos %s")
	ProyectoBaseAEspLoQuePesa    = idioma.Nuevo1[string]("Largest: %s.", "Lo que más pesa: %s.")
	ProyectoBaseAEspSubirTope    = t("The installation admin can raise the limit.", "La administración de la instalación puede subir el tope.")
	ProyectoBaseAEspOcultos      = idioma.NuevoPlural("%s project you can't see", "%s projects you can't see", "%s proyecto que no puedes ver", "%s proyectos que no puedes ver")

	ProyectoBaseAEspCodigo          = t("Code and history", "Código e historial")
	ProyectoBaseAEspCodigoNota      = t("History keeps what was deleted: removing files doesn't shrink it.", "El historial conserva lo borrado: quitar archivos no lo encoge.")
	ProyectoBaseAEspSubidas         = t("Uploads that haven't landed yet", "Subidas que todavía no entraron")
	ProyectoBaseAEspCopiaGit        = t("Copy for git clone", "Copia para git clone")
	ProyectoBaseAEspCopiaGitNota    = t("What git clone downloads. It counts towards the project’s space and only goes away when the project is deleted.", "Lo que baja git clone. Cuenta en el espacio del proyecto y solo se va al borrar el proyecto.")
	ProyectoBaseAEspSubidasEstaNota = t("A rejected change can take up space until the next cleanup.", "Un cambio rechazado puede ocuparlo hasta la siguiente limpieza.")
	ProyectoBaseAEspVersiones       = t("Releases", "Versiones")
	ProyectoBaseAEspVersionesNota   = t("Attachments, downloads and notes.", "Adjuntos, descargables y notas.")
	ProyectoBaseAEspPaquetes        = t("Packages", "Paquetes")
	ProyectoBaseAEspPaquetesNota    = t("Files, README and metadata.", "Archivos, README y metadatos.")
	ProyectoBaseAEspArchivosEjec    = t("Run files", "Archivos de ejecuciones")
	ProyectoBaseAEspArchivosEjecN   = t("What tasks left on runners.", "Lo que dejaron las tareas en runners.")
	ProyectoBaseAEspRegistros       = t("Run logs", "Registros de ejecuciones")
	ProyectoBaseAEspRegistrosNota   = t("The log and final output of each run.", "Registro y salida final de cada una.")
	ProyectoBaseAEspPropuestas      = t("Proposal content", "Contenido de propuestas")
	ProyectoBaseAEspPropuestasNota  = t("Outside content is charged to whoever proposed it, and part of what's merged may not count.", "Lo de fuera lo paga quien lo propuso, y parte de lo unido puede no contar.")
	ProyectoBaseAEspImagenes        = t("Images and files in issues", "Imágenes y archivos en issues")
	ProyectoBaseAEspImagenesNota    = t("Charged to whoever uploads them.", "Las paga quien las sube.")
	ProyectoBaseAEspPortada         = t("Cover and wiki", "Portada y wiki")
	ProyectoBaseAEspPortadaNota     = t("The cover image and the wiki images.", "La imagen de portada y las de la wiki.")
	ProyectoBaseAEspChecks          = t("CI checks and analysis", "Comprobaciones de CI y análisis")
	ProyectoBaseAEspChecksNota      = t("Reported statuses, their history and saved analysis reports.", "Los estados reportados, su historial y los informes de análisis guardados.")
	ProyectoBaseAEspConversacion    = t("Conversation", "Conversación")
	ProyectoBaseAEspConversacionN   = t("Comments, issues and incident notes.", "Comentarios, issues y notas de incidente.")
)

// Estado del servicio, imágenes y mapas.
var (
	ProyectoBaseAEstadoWeb      = t("Web", "Web")
	ProyectoBaseAEstadoCodigo   = t("Code engine", "Motor de código")
	ProyectoBaseAEstadoTrabajos = t("Background jobs", "Trabajos en segundo plano")

	ProyectoBaseAImgElige       = t("Choose a JPG, PNG, WebP or GIF image up to 4 MB.", "Elige una imagen JPG, PNG, WebP o GIF de hasta 4 MB.")
	ProyectoBaseAImgPesa        = t("The image is over 4 MB. Make it smaller and upload it again.", "La imagen pesa más de 4 MB. Redúcela y vuelve a subirla.")
	ProyectoBaseAImgFormato     = t("Use JPG, PNG, WebP or GIF: that file isn't an image in any of those formats.", "Usa JPG, PNG, WebP o GIF: ese archivo no es una imagen de esos formatos.")
	ProyectoBaseAImgPixeles     = t("The image has too many pixels (at most 20 megapixels and 16,384 per side; less for a large PNG). Make it smaller and upload it again.", "La imagen tiene demasiados píxeles (como mucho 20 megapíxeles y 16 384 de lado; menos si es un PNG grande). Redúcela y vuelve a subirla.")
	ProyectoBaseAImgLogoPesa    = t("The logo is over 64 KB: use a smaller image.", "El logo pesa más de 64 KB: usa una imagen más pequeña.")
	ProyectoBaseAImgLogoFormato = t("Use JPG, PNG, WebP or GIF for the logo.", "Usa JPG, PNG, WebP o GIF para el logo.")
	ProyectoBaseAImgLogoPixeles = t("The logo is too large (over 4 megapixels or 4096 pixels per side). Make it smaller and upload it again.", "El logo es demasiado grande (más de 4 megapíxeles o de 4096 píxeles de lado). Redúcelo y vuelve a subirlo.")

	ProyectoBaseAGeoNoEs      = t("this isn't GeoJSON: it's missing a “type” of Feature, FeatureCollection or geometry", "no es un GeoJSON: falta un «type» de Feature, FeatureCollection o geometría")
	ProyectoBaseAGeoJSON      = t("the JSON isn't valid", "el JSON no es válido")
	ProyectoBaseAGeoGrande    = t("the file is too large to draw", "el archivo pasa del tope para dibujarlo")
	ProyectoBaseAGeoPunto     = t("Point", "Punto")
	ProyectoBaseAGeoPuntos    = t("Points", "Puntos")
	ProyectoBaseAGeoLinea     = t("Line", "Línea")
	ProyectoBaseAGeoLineas    = t("Lines", "Líneas")
	ProyectoBaseAGeoPoligono  = t("Polygon", "Polígono")
	ProyectoBaseAGeoPoligonos = t("Polygons", "Polígonos")
	ProyectoBaseAGeoVarias    = t("Several geometries", "Varias geometrías")
)
