package textos

import (
	"context"
	"errors"
	"time"

	"jighub/internal/idioma"
)

// Entrega, primera tanda: congelación, despliegues, versiones, tareas, subir y descargar código, borrado de proyectos y
// exportación.

// ---------- frases y errores del dominio ----------

// EntregaAFrase es una frase ya con sus datos, que se escribe en el idioma de quien la lee.
type EntregaAFrase func(context.Context) string

// EntregaAES es el contexto de lo que va siempre en español: lo que reciben la API y el MCP, y lo que se guarda.
func EntregaAES() context.Context { return idioma.Con(context.Background(), "es") }

// ES es la frase en español.
func (f EntregaAFrase) ES() string { return f(EntregaAES()) }

// entregaAConDatos es un error del dominio con datos: Error() y su tipo siguen siendo los de antes. Tiene Mensaje, así que
// lo traducen idioma.Mensaje, auth.Mensaje y EntregaAMensaje.
type entregaAConDatos struct {
	error
	dice EntregaAFrase
}

func (e entregaAConDatos) Unwrap() error                       { return e.error }
func (e entregaAConDatos) Mensaje(ctx context.Context) string  { return e.dice(ctx) }
func (e entregaAConDatos) EnIdioma(ctx context.Context) string { return e.dice(ctx) }

// entregaAFijo es lo mismo sin datos: también lo traduce idioma.Mensaje.
type entregaAFijo struct {
	error
	t idioma.Texto
}

func (e entregaAFijo) Unwrap() error       { return e.error }
func (e entregaAFijo) Texto() idioma.Texto { return e.t }

// EntregaAConFrase da a err su traducción con datos; nil sigue siendo nil.
func EntregaAConFrase(err error, f EntregaAFrase) error {
	if err == nil {
		return nil
	}
	return &entregaAConDatos{err, f} // puntero: dos errores se pueden comparar sin que el programa caiga
}

// EntregaAConTexto da a err su traducción; nil sigue siendo nil.
func EntregaAConTexto(err error, t idioma.Texto) error {
	if err == nil {
		return nil
	}
	return &entregaAFijo{err, t}
}

// EntregaAMensaje es lo que la web enseña de err en el idioma de ctx.
func EntregaAMensaje(ctx context.Context, err error) string {
	var con interface{ EnIdioma(context.Context) string }
	if errors.As(err, &con) {
		return con.EnIdioma(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

type entregaAVisto struct {
	error
	msg string
}

func (e entregaAVisto) Error() string { return e.msg }
func (e entregaAVisto) Unwrap() error { return e.error }

// EntregaAVisto es err con Error() en el idioma de ctx, para las respuestas de la web que enseñan err.Error().
func EntregaAVisto(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if m := EntregaAMensaje(ctx, err); m != err.Error() {
		return &entregaAVisto{err, m}
	}
	return err
}

// EntregaACuando escribe un instante en UTC, diciéndolo.
func EntregaACuando(ctx context.Context, t time.Time) string {
	return idioma.DiaHora(ctx, t.UTC()) + " UTC"
}

// ---------- congelación ----------

var (
	EntregaATodoProyectoMin  = t("the whole project", "todo el proyecto")
	EntregaAElTroncoMin      = idioma.Nuevo1[string]("trunk “%s”", "el tronco «%s»")
	EntregaAElProyectoMay    = t("The project", "El proyecto")
	EntregaAElTroncoMay      = idioma.Nuevo1[string]("Trunk “%s”", "El tronco «%s»")
	EntregaACongeladoHasta   = idioma.Nuevo1[string](" is frozen until %s", " está congelado hasta el %s")
	EntregaASeCongela        = idioma.Nuevo2[string, string](" freezes on %s and stays frozen until %s", " se congela el %s y sigue así hasta el %s")
	EntregaAFrenoMotivo      = idioma.Nuevo3[string, string, string]("%s%s. Reason: %s.", "%s%s. Motivo: %s.")
	EntregaAPropuestasSiguen = t(" The proposal trunks stay open: you can push versions, but not merge them.", " Los troncos de las propuestas siguen abiertos: se pueden subir versiones, no unirlas.")
	EntregaAPuedesSaltartela = t(" You can skip it: open a pass, with your reason, on the project’s Freeze window page.", " Puedes saltártela: abre un pase, con tu motivo, en la página Congelación del proyecto.")
	EntregaANoCambioNada     = t(" Nothing changed.", " No cambió nada.")

	EntregaASoloAdmin         = t("Freeze windows are added and removed by a person who manages the project.", "Las ventanas de congelación las pone y las quita una persona que administra el proyecto.")
	EntregaAEscribeMotivo     = t("Write the reason: it’s what people will see when they find the door closed.", "Escribe el motivo: es lo que verá quien se encuentre la puerta cerrada.")
	EntregaAMotivoLargo       = idioma.Nuevo1[int]("The reason can be up to %d characters.", "El motivo admite hasta %d caracteres.")
	EntregaATroncoPropuesta   = t("That trunk can’t be frozen. Proposal trunks aren’t frozen: freeze the trunk they merge into.", "Ese tronco no se puede congelar. Los troncos de las propuestas no se congelan: congela adonde se unen.")
	EntregaANoLeerTroncos     = t("We couldn’t read the project’s trunks in jig. Nothing was saved; try again.", "No pudimos leer los troncos del proyecto en jig. No se guardó nada; vuelve a intentarlo.")
	EntregaASinTroncoAbierto  = t("The project doesn’t have an open trunk with that name.", "El proyecto no tiene un tronco abierto que se llame así.")
	EntregaAMaxExcepciones    = idioma.Nuevo1[int]("A window allows up to %d people who can skip it.", "Una ventana admite hasta %d personas que puedan saltársela.")
	EntregaANoExcepcion       = idioma.Nuevo1[string]("@%s can’t be an exception: it has to be a person who can land changes in this project.", "@%s no puede quedar como excepción: tiene que ser una persona que pueda meter cambios en este proyecto.")
	EntregaADiHastaCuando     = t("Say until when it lasts.", "Di hasta cuándo dura.")
	EntregaAFinalPosterior    = idioma.Nuevo1[string]("The end has to be after the start and after the current time (%s).", "El final tiene que ser posterior al principio y a la hora de ahora (%s).")
	EntregaAMaxDias           = idioma.Nuevo1[int]("A window lasts at most %d days.", "Una ventana dura como mucho %d días.")
	EntregaAMaxDiasSemanal    = idioma.Nuevo1[int]("A window that repeats every week lasts at most %d days.", "Una ventana que se repite cada semana dura como mucho %d días.")
	EntregaAUnAnoAntes        = t("A window can be set at most one year ahead.", "Una ventana se pone con un año de antelación como mucho.")
	EntregaAArchivadoNoEntra  = t("The project is archived: nothing lands anymore.", "El proyecto está archivado: ya no entra nada.")
	EntregaAMaxVentanas       = idioma.Nuevo1[int]("The project already has %d unfinished windows, which is the maximum. Remove one.", "El proyecto ya tiene %d ventanas sin acabar, que son el máximo. Quita alguna.")
	EntregaAVentanaDeOrg      = t("The organization set this window: an owner removes it for every project, in Organization → Changes → Freeze window.", "Esta ventana la puso la organización: un dueño la quita entera, en Organización → Cambios → Congelación.")
	EntregaAVentanaNoExisteYa = t("That window doesn’t exist, already ended or was already removed.", "Esa ventana no existe, ya acabó o ya la quitaron.")
	EntregaAPorQueTeSaltas    = idioma.Nuevo1[int]("Write why you’re skipping the freeze window (up to %d characters): it’s recorded.", "Escribe por qué te saltas la congelación (hasta %d caracteres): queda apuntado.")
	EntregaASocketLocalPase   = t("This installation talks to jig over its local socket, where jig doesn’t tell people apart: a pass wouldn’t let anything in. To let something in you have to remove the window.", "Esta instalación habla con jig por su socket local, donde jig no distingue a las personas: un pase no dejaría entrar nada. Para dejar entrar algo hay que quitar la ventana.")
	EntregaAVentanaNoExiste   = t("That window doesn’t exist, already ended or was removed.", "Esa ventana no existe, ya acabó o la quitaron.")
	EntregaANoEstasEntre      = t("You’re not one of the people who can skip this window.", "No estás entre las personas que pueden saltarse esta ventana.")
	EntregaAVentanaNoEmpezo   = t("The window hasn’t started yet: you open the pass when it’s about to apply.", "La ventana todavía no empezó: el pase se abre cuando vaya a regir.")
)

var (
	EntregaAAuditPusoVentana   = t("Set a freeze window", "Puso una ventana de congelación")
	EntregaAAuditQuitoVentana  = t("Removed a freeze window", "Quitó una ventana de congelación")
	EntregaAAuditAbrioPase     = t("Opened a pass to skip a freeze window", "Abrió un pase para saltarse una congelación")
	EntregaAAuditEntroConPase  = t("A change landed during a freeze window, with a pass", "Entró un cambio durante una congelación, con pase")
	EntregaAAuditFreno         = t("A freeze window stopped a land or a pass", "Una congelación frenó una entrada o un pase")
	EntregaAAuditEntroCongela  = t("A change landed during a freeze window", "Entró un cambio durante una congelación")
	EntregaAAuditPidioPase     = t("Requested a pass to skip a freeze window", "Pidió un pase para saltarse una congelación")
	EntregaAAuditDescartoPase  = t("Dismissed a pass request", "Descartó una petición de pase")
	EntregaATodoProyecto       = t("Whole project", "Todo el proyecto")
	EntregaATroncoAmbito       = idioma.Nuevo1[string]("Trunk “%s”", "Tronco «%s»")
	EntregaACongelacion        = t("Freeze window", "Congelación")
	EntregaANoLeerVentanas     = t("We couldn’t read the freeze windows", "No pudimos leer las ventanas de congelación")
	EntregaANoSeCambioRecarga  = t("Nothing changed. Reload the page.", "No se cambió nada. Vuelve a cargar la página.")
	EntregaAEscribeFechas      = t("Write the dates as day and time, in UTC.", "Escribe las fechas como día y hora, en UTC.")
	EntregaANoPuedesVentanas   = t("You can’t set windows here", "No puedes poner ventanas aquí")
	EntregaANoGuardoVentana    = t("The window couldn’t be saved. Nothing changed.", "No se pudo guardar la ventana. No cambió nada.")
	EntregaAVentanaPuesta      = idioma.Nuevo1[string]("Window set until %s.", "Ventana puesta hasta el %s.")
	EntregaAVentanaSinJig      = t(" It isn’t applied in jig yet: it retries by itself. The jighub web and API already respect it.", " Aún no está aplicada en jig: se reintenta sola. La web y la API de jighub ya la respetan.")
	EntregaAVentanaConJig      = t(" jig applies it: it also stops what lands with jig.", " jig la aplica: frena también lo que entre con jig.")
	EntregaAVentanaSoloWeb     = t(" It stops the jighub web and API; what lands with jig isn’t stopped.", " Frena la web y la API de jighub; lo que entre con jig no se frena.")
	EntregaAVentanaQuitada     = t("Window removed.", "Ventana quitada.")
	EntregaAVentanaQuitadaJig  = t("Window removed in jighub, but jig hasn’t removed it yet and may keep stopping changes. It retries by itself.", "Ventana quitada en jighub, pero jig aún no la quitó y puede seguir frenando. Se reintenta sola.")
	EntregaAPaseAbierto        = idioma.Nuevo1[string]("Pass open until %s. It applies to what you do with your account.", "Pase abierto hasta el %s. Vale para lo que hagas con tu cuenta.")
	EntregaAPaseSinJig         = t(" jig doesn’t know about it yet: it retries by itself and, until then, it may reject your changes.", " jig aún no lo sabe: se reintenta solo y, hasta entonces, puede rechazar tus cambios.")
	EntregaAPasePedido         = t("Pass requested. Whoever manages the project decides; you’ll get a notification.", "Pase pedido. Quien administra el proyecto lo decide; te llega un aviso.")
	EntregaAPaseDe             = idioma.Nuevo2[string, string]("Pass for @%s open until %s.", "Pase de @%s abierto hasta el %s.")
	EntregaAPeticionDescartada = t("Request dismissed.", "Petición descartada.")
	EntregaAElProyectoMin      = t("the project", "el proyecto")
	EntregaACongeladoBanner    = idioma.Nuevo3[string, string, string]("Frozen %s until %s: %s", "Congelado %s hasta el %s: %s")
	EntregaASeCongelaBanner    = idioma.Nuevo3[string, string, string]("On %s, %s freezes: %s", "El %s se congela %s: %s")
	EntregaASinAplicarJig      = t(" (not applied in jig yet)", " (aún sin aplicar en jig)")
	EntregaAConJigNoFrena      = t(" (what lands with jig isn’t stopped)", " (lo que entre con jig no se frena)")
	EntregaAVerVentana         = t("View the window", "Ver la ventana")

	EntregaANoLeerCongelaciones = t("We couldn’t read the freeze windows", "No pudimos leer las congelaciones")
	EntregaACadaProyecto        = t("Every whole project", "Cada proyecto entero")
	EntregaATroncoPrincipalCada = t("The main trunk of every project", "El tronco principal de cada proyecto")
	EntregaAProyectos           = idioma.NuevoPlural("%s project", "%s projects", "%s proyecto", "%s proyectos")
	EntregaANoGuardoCongelacion = t("The freeze window couldn’t be saved. Nothing changed.", "No se pudo guardar la congelación. No cambió nada.")
	EntregaACongelacionPuesta   = idioma.Nuevo1[string]("Freeze window set until %s.", "Congelación puesta hasta el %s.")
	EntregaACongelacionQuitada  = t("Freeze window removed from every project.", "Congelación quitada de todos los proyectos.")
)

var (
	EntregaASubtitulo          = t("Dates when a trunk doesn’t take changes. All times are UTC.", "Fechas en que un tronco no admite cambios. Todas las horas son UTC.")
	EntregaAVentanas           = t("Windows", "Ventanas")
	EntregaASinVentanas        = t("None set or scheduled.", "No hay ninguna puesta ni programada.")
	EntregaAPasesPedidos       = t("Pass requests", "Pases pedidos")
	EntregaAHastaEl            = idioma.Nuevo1[string]("until %s", "hasta el %s")
	EntregaAMotivoEs           = idioma.Nuevo1[string]("Reason: %s", "Motivo: %s")
	EntregaAAbrirPase          = t("Open the pass", "Abrir el pase")
	EntregaAAbrirPaseDe        = idioma.Nuevo1[string]("Open the pass for %s", "Abrir el pase de %s")
	EntregaARetirar            = t("Withdraw", "Retirar")
	EntregaARechazarPaseDe     = idioma.Nuevo1[string]("Reject the pass for %s", "Rechazar el pase de %s")
	EntregaAQueFrena           = t("What it stops", "Qué frena")
	EntregaAFrenaWeb           = t("In the jighub web and API, always: editing, uploading, merging proposals, reverting, applying suggestions, approving held changes and pulling changes from a mirror.", "En la web y la API de jighub, siempre: editar, subir, unir propuestas, revertir, aplicar sugerencias, aprobar lo retenido y traer cambios de un espejo.")
	EntregaARevisarSigue       = t("Reviewing is still possible.", "Revisar se puede seguir.")
	EntregaAProponerSigue      = t("Proposing and reviewing are still possible.", "Proponer y revisar se puede seguir.")
	EntregaACon                = t("With", "Con")
	EntregaAConJigRed          = t("too, from another machine or through its server’s local socket: jig applies the window, whether it covers the whole project or a single trunk.", "también, desde otra máquina o por el socket local de su servidor: la ventana la aplica jig, sea de todo el proyecto o de un solo tronco.")
	EntregaAVerificadorNo      = t("jig’s verifier doesn’t revert in a frozen trunk either: it opens an incident that waits for a person and shows up in", "El verificador de jig tampoco revierte en un tronco congelado: abre un incidente que espera a una persona y sale en")
	EntregaAProyectoDejaProp   = t("A whole-project window leaves the proposal trunks open in jig: you can keep pushing versions, but not merge them.", "Una ventana de todo el proyecto deja abiertos en jig los troncos de las propuestas: se pueden seguir subiendo versiones, pero no unirlas.")
	EntregaAProyectoCierraProp = t("A whole-project window also closes the proposal trunks in jig: you can’t push new versions. To keep proposing, freeze only", "Una ventana de todo el proyecto cierra en jig también los troncos de las propuestas: no se pueden subir versiones nuevas. Para seguir proponiendo, congela solo")
	EntregaASinPasesLocal      = t("This installation talks to jig over its local socket, where jig doesn’t tell people apart: passes don’t work. To let something in you have to remove the window.", "Esta instalación habla con jig por su socket local, donde jig no distingue a las personas: los pases no sirven. Para dejar entrar algo hay que quitar la ventana.")
	EntregaADesdeOtraTronco    = t("from another machine too: no permission to land changes in the frozen trunk is handed out, or in any trunk if the window covers the whole project. A permission handed out just before stays valid for up to 5 minutes.", "desde otra máquina también: no se recibe permiso para entrar cambios en el tronco congelado, o en ninguno si la ventana es de todo el proyecto. Un permiso entregado justo antes vale hasta 5 minutos.")
	EntregaADesdeOtraProyecto  = t("from another machine, only if the window covers the whole project: no permission to land changes is handed out. A permission handed out just before stays valid for up to 5 minutes.", "desde otra máquina, solo si la ventana es de todo el proyecto: no se recibe permiso para entrar cambios. Un permiso entregado justo antes vale hasta 5 minutos.")
	EntregaAUnTroncoNoFrena    = t("A single-trunk window doesn’t stop", "La ventana de un solo tronco no frena a")
	EntregaAUnTroncoPermiso    = t(", because its permission is per project: here there’s only the notice. To stop it, freeze the whole project.", ", porque su permiso es por proyecto: aquí solo queda el aviso. Para frenarlo, congela todo el proyecto.")
	EntregaALocalEntra         = t("This installation talks to jig over its local socket, so what lands with", "Esta instalación habla con jig por su socket local, así que lo que entre con")
	EntregaALocalEntraFin      = t("isn’t stopped: here there’s only the notice.", "no se frena: aquí solo queda el aviso.")
	EntregaANoFrenaLocal       = t("It doesn’t stop what comes in through the jig server’s local socket, or the reverts jig’s verifier does on its own.", "No frena lo que entra por el socket local del servidor de jig ni las reversiones que hace solo el verificador de jig.")
	EntregaAComoFuncionan      = t("How freeze windows work", "Cómo funcionan las ventanas")
	EntregaAPonerVentanaTit    = t("Set a window", "Poner una ventana")
	EntregaAQueSeCongela       = t("What gets frozen", "Qué se congela")
	EntregaASoloPrincipal      = t("Only the main trunk", "Solo el tronco principal")
	EntregaASoloTronco         = idioma.Nuevo1[string]("Only trunk %s", "Solo el tronco %s")
	EntregaADesdeUTC           = t("From (UTC)", "Desde (UTC)")
	EntregaAVacioAhora         = t("Empty: from now.", "Vacío: desde ahora.")
	EntregaAHastaUTC           = t("Until (UTC)", "Hasta (UTC)")
	EntregaAMaximo92           = t("At most 92 days after the start.", "Como mucho 92 días después del principio.")
	EntregaAVePuerta           = t("Shown to people who find the door closed. Up to 500 characters.", "Lo ve quien se encuentre la puerta cerrada. Hasta 500 caracteres.")
	EntregaAQuienSaltarsela    = t("Who can skip it", "Quién puede saltársela")
	EntregaAQuienPistaProy     = t("People who can land changes here. Each time they’ll have to write why.", "Personas que pueden meter cambios aquí. Cada vez tendrán que escribir por qué.")
	EntregaARepetirSemana      = t("Repeat every week (lasts at most 6 days)", "Repetir cada semana (dura como mucho 6 días)")
	EntregaAPonerVentana       = t("Set the window", "Poner la ventana")
	EntregaARigeAhora          = t("In effect", "Rige ahora")
	EntregaAProgramada         = t("Scheduled", "Programada")
	EntregaASinAplicarEnJig    = t("Not applied in jig", "Sin aplicar en jig")
	EntregaADelAl              = idioma.Nuevo2[string, string]("From %s to %s.", "Del %s al %s.")
	EntregaASeRepite           = t("Repeats every week at the same time; removing it ends the series.", "Se repite cada semana a la misma hora; quitarla acaba la serie.")
	EntregaAFrenaTresRed       = t("Stops the web, the API and jig over the network.", "Frena la web, la API y jig por red.")
	EntregaAFrenaWebAPI        = t("Stops the web and the API.", "Frena la web y la API.")
	EntregaAJigAunNo           = t("The jig server doesn’t have it yet: it retries by itself.", "El servidor de jig aún no la tiene: se reintenta sola.")
	EntregaAFrenaTres          = t("Stops the web, the API and jig.", "Frena la web, la API y jig.")
	EntregaAFrenaSinJig        = t("Stops the web and the API; what lands with jig isn’t stopped.", "Frena la web y la API; lo que entre con jig no se frena.")
	EntregaALaPuso             = idioma.Nuevo1[string]("Set by %s.", "La puso %s.")
	EntregaAPuedenSaltarsela   = idioma.Nuevo1[string]("Can be skipped by: %s.", "Pueden saltársela: %s.")
	EntregaATienePase          = idioma.Nuevo3[string, string, string]("%s has a pass until %s: %s", "%s tiene un pase hasta el %s: %s")
	EntregaAPorQueSaltas       = t("Why you’re skipping it", "Por qué te la saltas")
	EntregaAQuedaAuditoria     = t("It’s recorded in the audit log. The pass lasts one hour.", "Queda en la auditoría. El pase dura una hora.")
	EntregaAAbrirMiPase        = t("Open my pass", "Abrir mi pase")
	EntregaANecesitoEntrar     = t("I need to land something", "Necesito entrar algo")
	EntregaALoDecide           = t("Whoever manages the project decides. The pass lasts one hour.", "Lo decide quien administra el proyecto. El pase dura una hora.")
	EntregaAPedirPase          = t("Request a pass", "Pedir un pase")
	EntregaADeLaOrg            = t("From the organization", "De la organización")
	EntregaAQuitarVentanaDe    = idioma.Nuevo2[string, string]("Remove the window on %s that ends %s", "Quitar la ventana de %s que acaba el %s")
	EntregaAQuitadaSinJig      = t("Removed, not applied in jig", "Quitada, sin aplicar en jig")
	EntregaAYaNoFrena          = t("It no longer stops the web or the API. jig hasn’t confirmed it removed it and may keep stopping changes: it retries by itself.", "Ya no frena la web ni la API. jig aún no confirmó que la quitó y puede seguir frenando: se reintenta sola.")

	EntregaASubtituloOrg      = t("Dates when no project in the organization takes changes. All times are UTC.", "Fechas en que ningún proyecto de la organización admite cambios. Todas las horas son UTC.")
	EntregaASinVentanasOrg    = t("None set or scheduled for the whole organization.", "No hay ninguna puesta ni programada para toda la organización.")
	EntregaADelAlEn           = idioma.Nuevo3[string, string, string]("From %s to %s, in %s.", "Del %s al %s, en %s.")
	EntregaAQuitarCongelacion = idioma.Nuevo1[string]("Remove the freeze window that ends %s", "Quitar la congelación que acaba el %s")
	EntregaACongelarOrg       = t("Freeze the whole organization", "Congelar toda la organización")
	EntregaAQuienPistaOrg     = t("People in the organization. They open the pass in each project and write why.", "Personas de la organización. Abren el pase en cada proyecto y escriben por qué.")
	EntregaAPonerCongelacion  = t("Set the freeze window", "Poner la congelación")
)

var EntregaASoloPrincipalCada = t("Only the main trunk of every project", "Solo el tronco principal de cada proyecto")

// ---------- negativa de jig por congelación ----------

var (
	EntregaAJigCongelado    = idioma.Nuevo1[string]("Trunk “%s” is frozen", "El tronco «%s» está congelado")
	EntregaAJigHasta        = idioma.Nuevo1[string](" until %s", " hasta el %s")
	EntregaAJigMotivo       = idioma.Nuevo1[string](" Reason: %s.", " Motivo: %s.")
	EntregaAJigSigueAbierto = t(" The trunk stays open.", " El tronco sigue abierto.")
	EntregaAJigNoSeBorro    = t(" Nothing was deleted.", " No se borró nada.")
	EntregaAJigNoEntro      = t(" Nothing landed.", " No entró nada.")
	EntregaAJigTodoProyecto = t(" The window covers the whole project and jig closes the proposal trunks with it too.", " La ventana es de todo el proyecto y jig cierra con ella también los troncos de las propuestas.")
	EntregaAJigQuienAdmin   = t(" Whoever manages the project can remove the window on the Freeze window page; a pass just opened may take a minute to reach jig.", " Quien administra el proyecto puede quitar la ventana en la página Congelación; un pase recién abierto puede tardar un minuto en llegar a jig.")
)

// ---------- despliegues ----------

var (
	EntregaARetiraCambios   = idioma.Nuevo3[uint64, string, uint64]("@%d is older than what’s deployed to %s (@%d): it would remove changes and needs a person to approve it against what’s there now. Cancel this request and ask again.", "@%d es anterior a lo puesto en %s (@%d): retiraría cambios y necesita el visto bueno de una persona sobre lo que hay ahora. Cancela este pedido y vuelve a pedirlo.")
	EntregaAApruebaRetira   = idioma.Nuevo3[string, uint64, uint64]("Approving this removes changes: %s has @%d deployed and @%d would be deployed.", "Aprobar esto retira cambios: en %s está puesto @%d y se pondría @%d.")
	EntregaAApruebaSustit   = idioma.Nuevo1[uint64](" Check again what gets removed and approve saying that it replaces @%d.", " Vuelve a mirar qué se retira y aprueba indicando que sustituye a @%d.")
	EntregaANoPuedeAprobar  = idioma.Nuevo1[string]("%s isn’t a person who can approve in this project.", "%s no es una persona que pueda aprobar en este proyecto.")
	EntregaAMaxAprobadores  = idioma.Nuevo2[int, int]("At most %d people and %d teams per environment.", "Como mucho %d personas y %d equipos por entorno.")
	EntregaANoHayEquipo     = idioma.Nuevo1[string]("There is no team “%s” in the project’s organization.", "No hay ningún equipo «%s» en la organización del proyecto.")
	EntregaAPorQueBloquea   = t("Write why you’re locking it.", "Escribe por qué se bloquea.")
	EntregaAMotivoMax       = idioma.Nuevo1[int]("The reason can be at most %d characters.", "El motivo admite %d caracteres como mucho.")
	EntregaAYaBloqueado     = idioma.Nuevo1[string]("%s is already locked.", "%s ya está bloqueado.")
	EntregaANoBloqueado     = idioma.Nuevo1[string]("%s isn’t locked.", "%s no está bloqueado.")
	EntregaAQuienDesbloquea = idioma.Nuevo1[string]("The lock is removed by whoever set it, or by a person on the web who can deploy to %s or manage the project.", "El bloqueo lo quita quien lo puso, o una persona en la web que pueda desplegar en %s o ajustar el proyecto.")
	EntregaAIndicaTx        = t("Give the trunk @N that would be deployed.", "Indica el @N del tronco que se desplegaría.")
	EntregaANoEnPrincipal   = idioma.Nuevo1[uint64]("@%d isn’t in the main trunk.", "@%d no está en el tronco principal.")
)

// ---------- versiones ----------

var (
	EntregaAMaxSecciones    = idioma.Nuevo1[int]("Notes can have up to %d sections.", "Las notas admiten hasta %d secciones.")
	EntregaANombreEtiqueta  = idioma.Nuevo1[string]("“%s” isn’t a label name: up to 50 characters, with no quotes or commas.", "«%s» no es un nombre de etiqueta: hasta 50 caracteres, sin comillas ni comas.")
	EntregaAMaxEtiquetas    = idioma.Nuevo2[string, int]("%s can have up to %d labels.", "%s admite hasta %d etiquetas.")
	EntregaACadaSeccion     = t("Each section", "Cada sección")
	EntregaAListaExclusion  = t("The exclusion list", "La lista de exclusión")
	EntregaATituloSeccion   = idioma.Nuevo1[int]("A section title can be up to %d characters.", "El título de una sección admite hasta %d caracteres.")
	EntregaASeccionSinLabel = idioma.Nuevo1[string]("Section “%s” has no labels.", "La sección «%s» no tiene ninguna etiqueta.")
	EntregaATituloReservado = idioma.Nuevo1[string]("“%s” is already the section for what doesn’t fit the others: use another title.", "«%s» ya es la sección de lo que no encaja en las demás: usa otro título.")
	EntregaASeccionRepetida = idioma.Nuevo1[string]("Section “%s” is repeated.", "La sección «%s» está repetida.")

	EntregaAHitoSigueAbierto = idioma.Nuevo2[string, string]("Milestone “%s” is still open (%s).", "El hito «%s» sigue abierto (%s).")
	EntregaAIssuesAbiertas   = idioma.NuevoPlural("%s open issue", "%s open issues", "%s issue abierta", "%s issues abiertas")
	EntregaACambiosN         = idioma.NuevoPlural("%s change", "%s changes", "%s cambio", "%s cambios")
	EntregaAPropuestasN      = idioma.NuevoPlural("%s open proposal", "%s open proposals", "%s propuesta abierta", "%s propuestas abiertas")
	EntregaANoSePreguntoJig  = idioma.Nuevo1[string]("We couldn’t ask jig whether %s is green.", "No se pudo preguntar a jig si %s está en verde.")
	EntregaAVerdeCompleto    = idioma.Nuevo2[string, string]("Full green is at %s: it reaches %s.", "El verde completo va por %s: llega hasta %s.")
	EntregaAVerdeRapido      = idioma.Nuevo2[string, string]("Green is at %s: it reaches %s. Full green hasn’t yet.", "El verde va por %s: llega hasta %s. El verde completo todavía no.")
	EntregaAAunNoVerificado  = idioma.Nuevo2[string, string]("%s isn’t verified yet: the last green is %s.", "%s todavía no está verificado: el último verde es %s.")
	EntregaASinVerde         = idioma.Nuevo2[string, string]("%s isn’t verified: trunk %s doesn’t have any green yet.", "%s no está verificado: el tronco %s todavía no tiene ningún verde.")
	EntregaAIncidenteAbierto = idioma.Nuevo1[string]("There is an open incident in %s.", "Hay un incidente abierto en %s.")
	EntregaARevertidoEn      = idioma.Nuevo2[uint64, uint64]("@%d (reverted in @%d)", "@%d (se revirtió en @%d)")
	EntregaALlevaRevertidos  = idioma.Nuevo3[string, string, string]("It includes %s reverted after %s: %s.", "Lleva %s que se revirtió después de %s: %s.")
	EntregaAHitoConAbiertas  = idioma.Nuevo3[string, string, int]("Milestone “%s” has %s (%d closed).", "El hito «%s» tiene %s (%d cerradas).")
	EntregaAHitoSinAbiertas  = idioma.Nuevo2[string, int]("Milestone “%s” has no open issues (%d closed).", "El hito «%s» no tiene issues abiertas (%d cerradas).")
	EntregaAHitoSinUnir      = idioma.Nuevo2[string, string]("Milestone “%s” has %s not merged.", "El hito «%s» tiene %s sin unir.")
	EntregaASinNotas         = t("It has no written notes.", "No tiene notas escritas.")

	EntregaADiscoCasiLleno   = t("The server’s disk is almost full: files aren’t being generated. Ask for them again later.", "El servidor tiene el disco casi lleno: no se generan archivos. Vuelve a pedirlos más tarde.")
	EntregaASinSitio         = t("The server has no room: files aren’t being generated. Ask for them again later.", "El servidor no tiene sitio: no se generan archivos. Vuelve a pedirlos más tarde.")
	EntregaASinEspacioArch   = t("There’s no space left to generate the files: free up room in Settings → Your work → Storage and ask for them again.", "No queda espacio para generar los archivos: libera sitio en Ajustes → Tu trabajo → Espacio y vuelve a pedirlos.")
	EntregaANoSeGeneraron    = t("The files couldn’t be generated. Ask for them again in a moment.", "No se pudieron generar los archivos. Vuelve a pedirlos en un momento.")
	EntregaAArchivoNoListo   = t("That file isn’t ready yet.", "Ese archivo todavía no está listo.")
	EntregaAArchivoNoEnDisco = t("The file isn’t on jighub’s disk: ask for it to be built again.", "El archivo no está en el disco de jighub: pide que se vuelva a construir.")
	EntregaAAlPublicar       = t("The files are prepared when the release is published.", "Los archivos se preparan al publicar la versión.")

	EntregaANombreInvalido   = t("The file name isn’t valid text.", "El nombre del archivo no es un texto válido.")
	EntregaANombreInvisibles = t("The file name has control or invisible characters.", "El nombre del archivo lleva caracteres de control o invisibles.")
	EntregaASinNombre        = t("The file has no name.", "El archivo no tiene nombre.")
	EntregaANombreLargo      = t("The file name can be up to 200 characters.", "El nombre del archivo admite hasta 200 caracteres.")
	EntregaANombreSha256     = t("A name ending in .sha256 is reserved for each file’s checksum: the checksum of what you upload is computed for you.", "Un nombre terminado en .sha256 se reserva para la suma de cada archivo: la suma de lo que subas se calcula sola.")
	EntregaANombreGenerado   = idioma.Nuevo1[string]("“%s” is the name of a file jighub generates for this release: use another.", "«%s» es el nombre de un archivo que jighub genera de esta versión: usa otro.")
	EntregaAYaHayBorralo     = idioma.Nuevo1[string]("There is already an attachment called “%s”: delete it before uploading another one like it.", "Ya hay un adjunto llamado «%s»: bórralo antes de subir otro igual.")
	EntregaAMaxAdjuntos      = idioma.Nuevo1[int64]("A release can have up to %d attachments. Delete one or put several in a zip.", "Una versión admite hasta %d adjuntos. Borra alguno o junta varios en un zip.")
	EntregaATopeAdjuntos     = idioma.Nuevo1[string]("This release’s attachments already fill the %s limit. Delete one before uploading more.", "Los adjuntos de esta versión ya ocupan el tope de %s. Borra alguno antes de subir más.")
	EntregaAAdjuntoVacio     = idioma.Nuevo1[string]("“%s” is empty: check that it was generated correctly.", "«%s» está vacío: comprueba que se generó bien.")
	EntregaAAdjuntoGrande    = idioma.Nuevo2[string, string]("“%s” is over the %s per-file limit. Split it, or publish it elsewhere and link it in the notes.", "«%s» pasa el tope de %s por archivo. Divídelo, o publícalo en otro sitio y enlázalo en las notas.")
	EntregaAAdjuntoNoCabe    = idioma.Nuevo3[string, string, string]("“%s” doesn’t fit: this release has %s left of %s for attachments. Delete one or upload it in another release.", "«%s» no cabe: a esta versión le quedan %s de los %s de adjuntos. Borra alguno o súbelo en otra versión.")
	EntregaAAdjuntoSeLleno   = idioma.Nuevo2[string, string]("“%s” doesn’t fit: the release’s %s attachment limit filled up. Delete one or upload it in another release.", "«%s» no cabe: se llenó el tope de %s de adjuntos de la versión. Borra alguno o súbelo en otra versión.")
	EntregaAYaHayAdjunto     = idioma.Nuevo1[string]("There is already an attachment called “%s”.", "Ya hay un adjunto llamado «%s».")
	EntregaAAdjuntoNoEnDisco = t("The attachment isn’t on jighub’s disk.", "El adjunto no está en el disco de jighub.")
)

// ---------- tareas ----------

var (
	EntregaATareaCambio      = t("The task changed since you saw it: check it and accept it again.", "la tarea cambió desde que la viste: revísala y acéptala otra vez")
	EntregaANoHayMaquina     = t("That machine isn’t assigned to this project or is revoked.", "esa máquina no está asignada a este proyecto o está revocada")
	EntregaATareaCambioDe    = idioma.Nuevo1[string](" Changed: %s.", " Cambió: %s.")
	EntregaALaApruebaEnWeb   = t(" A person who manages the project approves it, on the web, in Tasks.", " La aprueba una persona que administra el proyecto, en la web, en Tareas.")
	EntregaAArchivosOcultos  = t("(files the diff doesn’t show)", "(archivos que el diff no enseña)")
	EntregaANadieAprobo      = idioma.Nuevo1[string]("Nobody who manages the project has approved “%s” yet.", "Nadie que administre ha aprobado todavía «%s».")
	EntregaADefinicionNo     = idioma.Nuevo2[string, uint64]("The definition of “%s” isn’t the one approved at @%d.", "La definición de «%s» no es la aprobada en @%d.")
	EntregaACodigoNo         = idioma.Nuevo3[string, uint64, uint64]("The code of “%s” at @%d isn’t the one approved at @%d.", "El código de «%s» en @%d no es el aprobado en @%d.")
	EntregaANadieAcepto      = idioma.Nuevo1[string]("Nobody who manages the project has accepted “%s” as it’s defined.", "Nadie que administre ha aceptado «%s» tal como está definida.")
	EntregaAAnteriorAPuesto  = idioma.Nuevo3[uint64, string, uint64]("@%d is older than what’s deployed to %s (@%d)", "@%d es anterior a lo puesto en %s (@%d)")
	EntregaARetiraria        = idioma.Nuevo2[uint64, uint64](": it would remove changes @%d..@%d.", ": retiraría los cambios @%d..@%d.")
	EntregaAApuntaDespliegue = idioma.Nuevo2[uint64, string](" It needs a person’s approval: record a deployment of @%d to %s and, once it’s approved on the web, run it again.", " Necesita el visto bueno de una persona: apunta un despliegue de @%d en %s y, cuando lo aprueben en la web, vuelve a lanzarla.")

	EntregaAArchivosVigilados = idioma.Nuevo1[int](" Watched files changed: %d.", " Archivos cambiados de lo que vigila: %d.")
	EntregaATareaEspera       = idioma.Nuevo1[string]("Task “%s” is waiting for approval", "La tarea «%s» espera aprobación")
	EntregaALaApruebaAdmin    = t(" Whoever manages the project approves it, in Tasks.", " La aprueba quien administra el proyecto, en Tareas.")
	EntregaATareaAprobada     = idioma.Nuevo1[string]("Task “%s” approved", "Aprobada la tarea «%s»")
	EntregaAYaSePuede         = idioma.Nuevo1[string]("%s approved it: it can be run again.", "%s la aprobó: ya se puede volver a lanzar.")
	EntregaATareaSinAprobar   = idioma.Nuevo1[string]("Task “%s” not approved", "Sin aprobación la tarea «%s»")
	EntregaARetiroAceptacion  = idioma.Nuevo1[string]("%s withdrew the acceptance: it won’t run.", "%s retiró la aceptación: no se va a ejecutar.")
	EntregaATareaFallo        = idioma.Nuevo2[string, int64]("Task “%s” failed on @%d", "Falló la tarea «%s» sobre @%d")
	EntregaATareaCaduco       = idioma.Nuevo2[string, int64]("Task “%s” expired with no machine on @%d", "Caducó sin máquina la tarea «%s» sobre @%d")
	EntregaATareaPerdida      = idioma.Nuevo2[string, int64]("The machine of task “%s” was lost on @%d", "Se perdió la máquina de la tarea «%s» sobre @%d")
	EntregaASalioCon          = idioma.Nuevo1[int](" It exited with %d.", " Salió con %d.")
	EntregaASaleSola          = t(" It runs on its own: you won’t be notified again until it succeeds again.", " Sale sola: no se vuelve a avisar hasta que vaya bien otra vez.")
)

// ---------- exportar un proyecto ----------

var (
	EntregaANuncaSecretos    = t("Secrets, variables, tokens, keys of any kind and webhooks.", "Secretos, variables, tokens, llaves de cualquier clase y webhooks.")
	EntregaANuncaCorreos     = t("Account emails, members, teams, access and roles.", "Correos de las cuentas, miembros, equipos, accesos y roles.")
	EntregaANuncaSeguridad   = t("Security reports and notices, analysis results and detected secrets.", "Reportes y avisos de seguridad, resultados de análisis y secretos detectados.")
	EntregaANuncaOcultos     = t("The text of anything hidden by moderation, even if you can see it on the web.", "El texto de lo oculto por moderación, aunque tú puedas verlo en la web.")
	EntregaANuncaBorrado     = t("What was deleted, earlier versions of texts (except wiki pages), unsent review drafts and other people’s release drafts.", "Lo borrado, las versiones anteriores de los textos (menos las de las páginas de la wiki), los borradores de revisión sin enviar y los borradores de versión de otras personas.")
	EntregaANuncaTroncos     = t("The code of the other trunks and jig’s labels (the web’s markers are included, as a list).", "El código de los otros troncos y las etiquetas de jig (los marcadores de la web van, como lista).")
	EntregaANuncaOtros       = t("Filters, packages (their files are downloaded with `jh paquete bajar`), website, tasks and CI results.", "Filtros, paquetes (sus archivos se bajan con `jh paquete bajar`), sitio web, tareas y resultados de CI.")
	EntregaANuncaDiscusiones = t("From discussions: hidden ones, who voted and the timeline.", "De las discusiones: las ocultas, quién votó y la línea de tiempo.")
	EntregaANuncaPropuestas  = t("From proposals: earlier versions, images and the timeline, except submitted reviews.", "De las propuestas: las versiones anteriores, las imágenes y la línea de tiempo, menos las revisiones enviadas.")
	EntregaANuncaVersiones   = t("From releases: the files jighub generates from the code and the download counts.", "De las versiones: los archivos que genera jighub a partir del código y los contadores de descargas.")
)

var (
	EntregaACodigoNoServidor     = t("The code isn’t included: this server can’t read it.", "El código no va: este servidor no puede leerlo.")
	EntregaACodigoNoPorque       = idioma.Nuevo1[string]("The code isn’t included: %s", "El código no va: %s")
	EntregaAEnlacesSimbolicos    = idioma.Nuevo1[int]("Symbolic links included as a text file with their target: %d.", "Enlaces simbólicos que van como archivo de texto con su destino: %d.")
	EntregaANombreNoZip          = idioma.Nuevo1[int]("Code files left out because their name can’t go in a zip: %d.", "Archivos del código que no van porque su nombre no puede ir en un zip: %d.")
	EntregaAIssuesNoServidor     = t("Issues, labels and milestones aren’t included: this server can’t export them.", "Los issues, las etiquetas y los hitos no van: este servidor no puede exportarlos.")
	EntregaAIssuesApagada        = t("The Issues section is off: its issues are included anyway.", "La sección Issues está apagada: sus issues van igual.")
	EntregaAIssuesNoPorque       = idioma.Nuevo1[string]("Issues, labels and milestones aren’t included: %s", "Los issues, las etiquetas y los hitos no van: %s")
	EntregaAIssuesOcultos        = idioma.Nuevo1[int]("Issue comments hidden by moderation, included without text: %d.", "Comentarios de issues ocultos por moderación, que van sin texto: %d.")
	EntregaAIssuesImagenes       = idioma.Nuevo1[int]("Issue images left out because they’re larger than allowed: %d.", "Imágenes de issues que no van porque pesan más de lo que se admite: %d.")
	EntregaASoloPropuestas       = idioma.Nuevo1[int]("Only the first %d proposals are included.", "Solo van las primeras %d propuestas.")
	EntregaAPropuestasSinDiff    = idioma.Nuevo2[int64, int]("Proposals without their diff because together they exceed %d MiB: %d.", "Propuestas sin su diff porque entre todos pasan de %d MiB: %d.")
	EntregaAPropuestasOcultos    = idioma.Nuevo1[int]("Proposal comments hidden by moderation, included without text: %d.", "Comentarios de propuestas ocultos por moderación, que van sin texto: %d.")
	EntregaASoloVersiones        = idioma.Nuevo1[int]("Only the first %d releases are included.", "Solo van las primeras %d versiones.")
	EntregaABorradoresOtros      = idioma.Nuevo1[int]("Other people’s release drafts, not included: %d.", "Borradores de versión de otras personas, que no van: %d.")
	EntregaAAdjuntoFuera         = idioma.Nuevo3[string, string, string]("Attachment “%s” of release %s isn’t included: %s.", "No va el adjunto «%s» de la versión %s: %s.")
	EntregaAServidorNoLee        = t("this server can’t read it", "este servidor no puede leerlo")
	EntregaAPasaDe               = idioma.Nuevo1[int64]("it’s over %d MiB", "pasa de %d MiB")
	EntregaAJuntosPasan          = idioma.Nuevo1[int64]("the attachments together would exceed %d MiB", "los adjuntos juntos pasarían de %d MiB")
	EntregaASeQuito              = t("it was removed from the release while the file was being prepared", "se quitó de la versión mientras se preparaba el archivo")
	EntregaANoEstaEnDisco        = t("it isn’t on jighub’s disk", "no está en el disco de jighub")
	EntregaANombreNoPuedeZip     = t("its name can’t go in a zip", "su nombre no puede ir en un zip")
	EntregaAWikiNoServidor       = t("The wiki isn’t included: this server can’t read it.", "La wiki no va: este servidor no puede leerla.")
	EntregaAWikiApagada          = t("The Wiki section is off: its pages are included anyway.", "La sección Wiki está apagada: sus páginas van igual.")
	EntregaAWikiPaginaFuera      = idioma.Nuevo1[string]("Wiki page “%s” isn’t included: its address can’t be a file name.", "No va la página de la wiki «%s»: su dirección no puede ser un nombre de archivo.")
	EntregaAWikiHistoriaCorta    = idioma.Nuevo3[int, int64, int]("Wiki pages whose history isn’t complete because all together exceed %d versions or %d MiB: %d.", "Páginas de la wiki cuya historia no va entera porque entre todas pasa de %d versiones o de %d MiB: %d.")
	EntregaAWikiOcultas          = idioma.Nuevo1[int]("Wiki pages hidden by moderation, not included: %d.", "Páginas de la wiki ocultas por moderación, que no van: %d.")
	EntregaAWikiImagenes         = idioma.Nuevo2[int64, int]("Wiki images left out because all together they exceed %d MiB: %d.", "Imágenes de la wiki que no van porque entre todas pasan de %d MiB: %d.")
	EntregaADejadoFuera          = idioma.Nuevo2[int64, int]("Files left in requests that aren’t included because all together they exceed %d MiB: %d.", "Archivos dejados en pedidos que no van porque entre todos pasan de %d MiB: %d.")
	EntregaASoloN                = idioma.Nuevo2[int, string]("Only %d %s are included.", "Solo van %d %s.")
	EntregaACambiosRegistro      = t("changes in the log (the newest ones)", "cambios en el registro (van los más nuevos)")
	EntregaARevisionesCambios    = t("change reviews", "revisiones de cambios")
	EntregaAPeticionesRevision   = t("review requests", "peticiones de revisión")
	EntregaASoloComentarios      = idioma.Nuevo1[int]("Only the comments of %d changes are included.", "Solo van los comentarios de %d cambios.")
	EntregaACambiosOcultos       = idioma.Nuevo1[int]("Comments on changes hidden by moderation, included without text: %d.", "Comentarios sobre cambios ocultos por moderación, que van sin texto: %d.")
	EntregaADesplieguesRecientes = idioma.Nuevo1[int]("Deployments: the %d most recent are included.", "Despliegues: van los %d más recientes.")

	// El LEEME del archivo, en el idioma de quien lo pidió. Los nombres de archivo no se traducen.
	EntregaALeemeTitulo        = idioma.Nuevo3[string, string, string]("# Export of %s\n\nPrepared on %s UTC by %s.\n\n", "# Exportación de %s\n\nPreparada el %s UTC por %s.\n\n")
	EntregaALeemeQueHay        = t("## What’s in it\n\n", "## Qué hay\n\n")
	EntregaALeemeCodigo        = idioma.Nuevo2[int, uint64]("- `codigo/`: %d files of principal at @%d.\n", "- `codigo/`: %d archivos de principal en @%d.\n")
	EntregaALeemeIssues        = idioma.Nuevo2[int, int]("- `issues/`: %d issues and %d comments, with labels, milestones and timeline (JSON lines).\n", "- `issues/`: %d issues y %d comentarios, con etiquetas, hitos y línea de tiempo (JSON por líneas).\n")
	EntregaALeemePropuestas    = idioma.Nuevo1[int]("- `propuestas/`: %d proposals; each folder has `propuesta.json`, `comentarios.jsonl`, `revisiones.jsonl` (reviews and approvals, as history: they approve nothing elsewhere) and, if there is one, `cambios.diff`.\n", "- `propuestas/`: %d propuestas; cada carpeta lleva `propuesta.json`, `comentarios.jsonl`, `revisiones.jsonl` (revisiones y vistos buenos, como historia: en otro sitio no aprueban nada) y, si hay, `cambios.diff`.\n")
	EntregaALeemeVersiones     = idioma.Nuevo1[int]("- `versiones/`: %d releases (`.json` and notes in `.md`), with their attachments in `versiones/adjuntos/`.\n", "- `versiones/`: %d versiones (`.json` y notas en `.md`), con sus adjuntos en `versiones/adjuntos/`.\n")
	EntregaALeemeWiki          = idioma.Nuevo1[int]("- `wiki/`: %d pages in Markdown; `wiki/historial/` has the versions of each one (JSON lines, newest first).\n", "- `wiki/`: %d páginas en Markdown; `wiki/historial/` lleva las versiones de cada una (JSON por líneas, la más nueva primero).\n")
	EntregaALeemeDejado        = idioma.Nuevo1[int]("- `dejado/`: %d files left in requests (“What it left you”); `dejado/indice.json` says which issue or @N each one belongs to, its version, who left it and when.\n", "- `dejado/`: %d archivos dejados en pedidos («Lo que te dejó»); `dejado/indice.json` dice de qué issue o @N es cada uno, su versión, quién lo dejó y cuándo.\n")
	EntregaALeemeDejadoPruebas = idioma.Nuevo1[int]("- `dejado/pruebas.json`: proofs of %d requests (what changes, the try link, the captions and the @N it covers); the screenshots are files left in the request.\n", "- `dejado/pruebas.json`: pruebas de %d pedidos (qué cambia, el enlace para probar, los pies de las capturas y los @N que demuestra); las capturas son archivos dejados en el pedido.\n")
	EntregaALeemeDiscusion     = idioma.Nuevo1[int]("- `discusiones/`: %d discussions; each folder has `discusion.json` and `comentarios.jsonl`, where the text of the discussion is the one with role `description`; the images and files they link to are in `discusiones/-/`.\n", "- `discusiones/`: %d discusiones; cada carpeta lleva `discusion.json` y `comentarios.jsonl`, donde el texto de la discusión es el de papel `description`; las imágenes y archivos que enlazan, en `discusiones/-/`.\n")
	EntregaALeemeHistoria      = idioma.Nuevo2[string, uint64]("- `%s`: the code history up to @%d, for Git.\n", "- `%s`: la historia del código hasta @%d, para Git.\n")
	EntregaALeemeCambiosA      = idioma.Nuevo2[int, int]("- `cambios/`: what was said about changes already in: `registro.jsonl` (%d changes with their reason and notes), `revisiones.jsonl` (%d)", "- `cambios/`: lo dicho de los cambios ya dentro: `registro.jsonl` (%d cambios con su motivo y sus notas), `revisiones.jsonl` (%d)")
	EntregaALeemeCambiosB      = idioma.Nuevo2[int, int](", `peticiones.jsonl` (%d) and, for the %d commented changes, `cambios/N/comentarios.jsonl`. Only files that have something are there.\n", ", `peticiones.jsonl` (%d) y, de los %d cambios comentados, `cambios/N/comentarios.jsonl`. Solo están los archivos que tienen algo.\n")
	EntregaALeemeAjustes       = t("- `ajustes.json`: how it’s configured (data, sections, rules, participation, proposals, trunks, agents, environments, automatic references, saved replies, recurring issues and automations).\n- `despliegues.json`: which @N was deployed to each environment, when and who asked for it (only if there was any).\n", "- `ajustes.json`: cómo está configurado (datos, secciones, reglas, participación, propuestas, troncos, agentes, entornos, referencias automáticas, respuestas guardadas, issues que se repiten y automatizaciones).\n- `despliegues.json`: qué @N se desplegó en cada entorno, cuándo y quién lo pidió (solo si hubo alguno).\n")
	EntregaALeemeMarcas        = t("- `marcadores.jsonl`, `incidentes/notas.jsonl` and `portada`: markers with their reason, incident notes and the cover image (only if there are any).\n", "- `marcadores.jsonl`, `incidentes/notas.jsonl` y `portada`: los marcadores con su motivo, las notas de los incidentes y la imagen de portada (solo si los hay).\n")
	EntregaALeemeIndice        = t("- `indice.json`: this same information for a program to read.\n\n", "- `indice.json`: esto mismo para leerlo con un programa.\n\n")
	EntregaALeemeOjo           = t("The code and texts are included as they are, including the paths `jig.toml` marks as `[export] private` and any key someone has written inside. Check it before passing it to anyone.\n\n", "El código y los textos van tal como están, incluidas las rutas que `jig.toml` marca `[export] private` y cualquier clave que alguien haya escrito dentro. Revísalo antes de pasárselo a nadie.\n\n")
	EntregaALeemeConHistoria   = idioma.Nuevo3[string, string, string]("## The code history\n\n`%s` is a `git bundle` with the principal branch, one commit per @N. To open it:\n\n```sh\n%s\n```\n\n%s\n\n", "## La historia del código\n\n`%s` es un `git bundle` con la rama principal, una confirmación por cada @N. Para abrirlo:\n\n```sh\n%s\n```\n\n%s\n\n")
	EntregaALeemeSinHistoria   = idioma.Nuevo2[string, string]("## The code history isn’t included\n\n%s\n\n`codigo/` is only the tip, without history. To take it with you:\n\n```sh\n%s\n```\n\n", "## La historia del código no va\n\n%s\n\n`codigo/` es solo la punta, sin historia. Para llevártela:\n\n```sh\n%s\n```\n\n")
	EntregaALeemeRecortado     = t("## What was cut from this file\n\n", "## Lo que se recortó en este archivo\n\n")
	EntregaALeemeNada          = t("Nothing: everything this export includes fit.\n", "Nada: cupo todo lo que esta exportación incluye.\n")
	EntregaALeemeNunca         = t("\n## What’s never included\n\n", "\n## Lo que nunca va\n\n")
)

// ---------- antes de subir ----------

var (
	EntregaAClavesNuevas   = idioma.Nuevo1[string]("new %s", "nuevas %s")
	EntregaAClavesQuitadas = idioma.Nuevo1[string]("gone %s", "ya no están %s")
	EntregaAAjusteCambia   = t("changes", "cambia")
)

// ---------- borrado de proyectos y altas sin terminar ----------

var (
	EntregaANadaApuntado       = t("There’s nothing recorded with that identifier.", "no hay nada apuntado con ese identificador")
	EntregaAAltaEnMarcha       = t("The creation is still running or being undone right now: wait and check again.", "el alta sigue en marcha o se está deshaciendo ahora: espera y vuelve a mirar")
	EntregaABorradoHecho       = t("The deadline passed and the project was deleted.", "Venció el plazo y el proyecto se borró.")
	EntregaABorradoRespaldo    = idioma.Nuevo1[string](" There’s a backup until %s (it can be removed earlier if space runs out); recovering it is up to whoever runs the server.", " Hay un respaldo hasta el %s (puede quitarse antes si falta espacio); recuperarlo es cosa de quien administra el servidor.")
	EntregaABorradoSinRespaldo = t(" No backup was kept: it can’t be recovered.", " No quedó respaldo: no se puede recuperar.")
	EntregaABorradoPregunta    = t(" If you need it, ask whoever runs the server right away whether a backup was kept.", " Si lo necesitas, pregunta enseguida a quien administra el servidor si quedó respaldo.")
	EntregaAEscribeNombre      = idioma.Nuevo1[string]("To schedule the deletion, type the project name exactly: “%s”.", "Para programar el borrado, escribe el nombre del proyecto exactamente: «%s».")
	EntregaASinConfirmacion    = t("Nothing was scheduled: the confirmation doesn’t say which project you saw. Open this page again and confirm once more.", "No se programó nada: la confirmación no dice qué proyecto viste. Vuelve a abrir esta página y confirma otra vez.")
	EntregaAYaProgramado       = idioma.Nuevo1[string]("“%s” already has a deletion scheduled.", "«%s» ya tiene un borrado programado.")
	EntregaANoProgramado       = idioma.Nuevo1[string]("“%s” has no deletion scheduled.", "«%s» no tiene ningún borrado programado.")
	EntregaACorreoProgramado   = idioma.Nuevo2[string, string]("@%s scheduled the project’s deletion. It stays archived and is deleted on %s (UTC). If it shouldn’t be deleted, cancel it here before then:", "@%s programó el borrado del proyecto. Queda archivado y se borra el %s (UTC). Si no debe borrarse, cancélalo aquí antes:")
	EntregaASeVaABorrar        = t("is going to be deleted", "se va a borrar")
	EntregaANoSeBorro          = t("wasn’t deleted", "no se borró")
	EntregaASeBorro            = t("was deleted", "se borró")
	EntregaAReabierto          = t("the project has been reopened", "el proyecto está reabierto")
	EntregaAVencioSinBorrar    = idioma.Nuevo1[string]("The deadline of the scheduled deletion passed and it wasn’t deleted: %s. The schedule was cancelled.", "Venció el plazo del borrado programado y no se borró: %s. La programación quedó anulada.")
)

// ---------- políticas de CI ----------

var (
	EntregaAPistaGitHub       = t("The `sub` is `repo:<owner>/<repository>:ref:refs/heads/<branch>` (or `:environment:<environment>`, `:pull_request`).", "El `sub` es `repo:<dueño>/<repositorio>:ref:refs/heads/<rama>` (o `:environment:<entorno>`, `:pull_request`).")
	EntregaAPistaGitLab       = t("The `sub` is `project_path:<group>/<project>:ref_type:branch:ref:<branch>`.", "El `sub` es `project_path:<grupo>/<proyecto>:ref_type:branch:ref:<rama>`.")
	EntregaAPermisoNoDaCI     = idioma.Nuevo1[string]("a CI policy can’t grant the permission “%s”", "el permiso «%s» no puede darlo una política de CI")
	EntregaAPermisoNoSirveCI  = idioma.Nuevo2[string, string]("the permission “%s” (%s) can’t be requested in a CI policy: the token it hands out doesn’t work for that. Keep an agent token with that permission in CI", "el permiso «%s» (%s) no se puede pedir en una política de CI: el token que entrega no sirve para eso. Guarda en la CI un token del agente con ese permiso")
	EntregaAEligePermiso      = t("choose at least one permission", "elige al menos un permiso")
	EntregaAVidaToken         = idioma.Nuevo2[int, int]("the token lifetime goes from %d to %d seconds", "la vida del token va de %d a %d segundos")
	EntregaAPatronVacio       = t("there’s an empty pattern", "hay un patrón vacío")
	EntregaAPatronLargo       = idioma.Nuevo1[int]("a pattern can have up to %d characters", "un patrón admite hasta %d caracteres")
	EntregaAPatronEspacio     = idioma.Nuevo1[string]("“%s” has a space or a control character", "«%s» lleva un espacio o un carácter de control")
	EntregaAAsteriscoSolo     = t("“*” alone would accept any token from the issuer: write a prefix such as repo:acme/*", "«*» solo aceptaría cualquier token del emisor: escribe un prefijo como repo:acme/*")
	EntregaAAsteriscoFinal    = idioma.Nuevo1[string]("“%s”: the “*” only works at the end, as a prefix", "«%s»: el «*» solo vale al final, como prefijo")
	EntregaAPrefijoCorto      = idioma.Nuevo1[string]("“%s”: the prefix is too short; fix at least the owner or group", "«%s»: el prefijo es demasiado corto; fija al menos el dueño o el grupo")
	EntregaAPrefijoFin        = idioma.Nuevo1[string]("“%s”: the prefix must end in “:” or “/” so it doesn’t match names that only start the same", "«%s»: el prefijo debe acabar en «:» o «/» para no casar con nombres que solo empiezan igual")
	EntregaAPrefijoDueno      = idioma.Nuevo2[string, string]("“%s”: with this issuer the sub prefix must fix the owner, for example %s", "«%s»: en este emisor el prefijo del sub debe fijar el dueño, por ejemplo %s")
	EntregaACondicionForma    = idioma.Nuevo1[string]("“%s”: write the condition as claim = pattern, for example repository_owner = acme", "«%s»: escribe la condición como claim = patrón, por ejemplo repository_owner = acme")
	EntregaAFaltaSub          = t("write at least one pattern for the sub: without it, any job from the issuer would get in", "escribe al menos un patrón para el sub: sin él, cualquier trabajo del emisor entraría")
	EntregaADemasiadosClaims  = idioma.Nuevo1[int]("too many claims with conditions (up to %d)", "son demasiados claims con condición (hasta %d)")
	EntregaAClaimInvalido     = idioma.Nuevo1[string]("“%s” isn’t a valid claim name (lowercase letters, digits and underscore)", "«%s» no es un nombre de claim válido (minúsculas, cifras y guion bajo)")
	EntregaAClaimReservado    = idioma.Nuevo1[string]("the claim “%s” can’t have conditions: jighub always checks it", "el claim «%s» no admite condiciones: jighub ya lo comprueba siempre")
	EntregaAClaimPatrones     = idioma.Nuevo2[string, int]("the claim “%s” can have up to %d patterns", "el claim «%s» admite hasta %d patrones")
	EntregaAEscribeAudiencia  = t("write the audience (aud) the CI job will ask for; for example, the address of this installation", "escribe la audiencia (aud) que pedirá el trabajo de CI; por ejemplo la dirección de esta instalación")
	EntregaAAudienciaEspacios = t("the audience can’t have spaces", "la audiencia no lleva espacios")
)

// ---------- git aislado ----------

var EntregaASinGitAislado = t("This installation doesn’t have the isolated git user set up (JIGHUB_GIT_SOCKET).", "esta instalación no tiene preparado el usuario aislado para git (JIGHUB_GIT_SOCKET)")

// ---------- incidentes de tronco ----------

var (
	EntregaATroncoDe       = idioma.Nuevo2[string, string]("%s (trunk %s)", "%s (tronco %s)")
	EntregaAIncidenteEn    = idioma.Nuevo1[string]("Incident opened in %s", "Incidente abierto en %s")
	EntregaAFrenaReversion = idioma.Nuevo1[string]("A freeze is holding back the revert in %s: waiting for a person", "Una congelación frena la reversión en %s: espera a una persona")
)

// ---------- llevarse una búsqueda ----------

var (
	EntregaADemasiadasBusquedas = t("Too many searches in a row", "Demasiadas búsquedas seguidas")
	EntregaAEsperaDescarga      = t("Wait a moment and download it again.", "Espera un momento y vuelve a descargarlo.")
	EntregaAIndiceArmandose     = t("The index is being built", "El índice se está armando")
	EntregaAVuelveDescarga      = t("Go back to the search and download it once the results appear.", "Vuelve a la búsqueda y descárgalo cuando aparezcan los resultados.")
	EntregaANadaDescargar       = t("There’s nothing to download", "No hay nada que descargar")
	EntregaAHazBusqueda         = t("First run a search that has results.", "Haz primero una búsqueda con resultados.")
	EntregaACSVIncompleto       = t("Incomplete: the search was cut off before looking at everything. Narrow it with path: and download it again.", "Incompleto: la búsqueda se cortó antes de mirarlo todo. Acótala con ruta: y vuelve a descargarlo.")
	EntregaACSVPrimeras         = t("For some files only the first matches are included.", "De algún archivo van solo las primeras coincidencias.")
)

// ---------- descargar el código ----------

var (
	EntregaAMarcadoresPrincipal = t("Markers belong to principal", "Los marcadores son de principal")
	EntregaAEnTroncoDescarga    = idioma.Nuevo1[string]("On trunk %s, download an @N or its tip.", "En el tronco %s descarga un @N o su punta.")
	EntregaATroncoNoExiste      = t("That trunk doesn’t exist", "Ese tronco no existe")
	EntregaANoHayTronco         = idioma.Nuevo1[string]("There’s no trunk called “%s” in this project.", "No hay un tronco llamado «%s» en este proyecto.")
	EntregaAArrobaNoExiste      = idioma.Nuevo1[uint64]("That @%d doesn’t exist yet", "Ese @%d todavía no existe")
	EntregaAElTroncoVaEnMismo   = idioma.Nuevo1[uint64]("The trunk is at @%d.", "El tronco va en @%d.")
	EntregaAEligeEntre          = idioma.Nuevo1[uint64](" Look at the tip or pick an @N between 1 and @%d.", " Mira la punta o elige un @N entre 1 y @%d.")
	EntregaAVezPorPersona       = idioma.Nuevo1[int]("%d downloads at a time per person are allowed", "Se permiten %d a la vez por persona")
	EntregaAYSinCuenta          = idioma.Nuevo1[int](" and %d without an account across the whole installation", " y %d sin cuenta en toda la instalación")
	EntregaAMuchasDescargas     = t("Too many downloads at once", "Hay demasiadas descargas a la vez")
	EntregaAEsperaTermine       = t(". Wait for one to finish and try again.", ". Espera a que termine alguna y vuelve a intentarlo.")
	EntregaAVezPorProyecto      = idioma.Nuevo1[int]("%d at a time per project are allowed, with a cap for the whole installation. Try again in a few seconds.", "Se permiten %d a la vez por proyecto, con un tope para toda la instalación. Vuelve a intentarlo en unos segundos.")
	EntregaACarpetaNoExiste     = idioma.Nuevo1[uint64]("That folder doesn’t exist at @%d", "Esa carpeta no existe en @%d")
	EntregaACarpetaOtroCambio   = t("It may have been created or deleted in another change. Download the whole project or pick another folder.", "Puede que se creara o se borrara en otro cambio. Descarga el proyecto entero o elige otra carpeta.")
	EntregaAProyectoCambio      = t("The project changed while the download was being prepared", "El proyecto cambió mientras se preparaba la descarga")
	EntregaAVuelveAPedir        = t("Request it again.", "Vuelve a pedirla.")
	EntregaAElCodigoDe          = idioma.Nuevo1[uint64]("The code at @%d", "El código de @%d")
	EntregaALaCarpetaEn         = idioma.Nuevo2[string, uint64]("Folder %s at @%d", "La carpeta %s en @%d")
	EntregaAArchivosN           = idioma.NuevoPlural("%s file", "%s files", "%s archivo", "%s archivos")
	EntregaAPesaEn              = idioma.Nuevo2[string, string](" is %s in %s. ", " pesa %s en %s. ")
	EntregaAMasGrande           = t(" is bigger than what can be put together here. ", " es más grande de lo que se puede armar aquí. ")
	EntregaATopeDescarga        = idioma.Nuevo2[string, string]("Downloads are capped at %s and %s. Download a smaller folder, or get the project with the jig CLI.", "La descarga tiene un tope de %s y %s. Descarga una carpeta más pequeña, o trae el proyecto con la CLI de jig.")
	EntregaADemasiadoGrande     = t("It’s too big to download in one go", "Es demasiado grande para descargarlo de una vez")

	EntregaADescargarAria    = idioma.Nuevo1[string]("Download %s", "Descargar %s")
	EntregaATodoElProyectoEn = t("The whole project at ", "Todo el proyecto en ")
	EntregaALaCarpeta        = t("Folder ", "La carpeta ")
	EntregaAEnMedio          = t(" at ", " en ")
	EntregaAZipNota          = t("Opens on Windows, macOS and Linux with nothing to install.", "Se abre en Windows, macOS y Linux sin instalar nada.")
	EntregaATarAntes         = t("Extract it with ", "Se extrae con ")
	EntregaATarDespues       = t(" in the terminal.", " en la terminal.")
	EntregaASumaSHA          = t("SHA-256 checksum:", "Suma SHA-256:")
	EntregaADelZip           = t("of the .zip", "del .zip")
	EntregaADelTar           = t("of the .tar.gz", "del .tar.gz")
	EntregaAEnTuMaquina      = t("Work on your machine", "Trabajar en tu máquina")
	EntregaASiVasACambiar    = t("If you’re going to change something: get the project with jig or git.", "Si vas a cambiar algo: trae el proyecto con jig o con git.")
	EntregaAPuntaDeAhora     = t("It downloads the current tip. The file name carries its @N.", "Baja la punta de ahora. El nombre del archivo lleva su @N.")
)

// ---------- subir desde el navegador ----------

var (
	EntregaASubirArchivos     = t("Upload files", "Subir archivos")
	EntregaASubirArchivosA    = idioma.Nuevo1[string]("Upload files to %s/", "Subir archivos a %s/")
	EntregaASubirAlTronco     = t("Upload to the trunk", "Subir al tronco")
	EntregaAProponerSubida    = t("Propose the upload", "Proponer la subida")
	EntregaAMotivoCambio      = t("Reason for the change", "Motivo del cambio")
	EntregaATituloPropuesta   = t("Proposal title", "Título de la propuesta")
	EntregaAHastaTotal        = idioma.Nuevo2[int, string]("Up to %d files and %s in total.", "Hasta %d archivos y %s en total.")
	EntregaAHastaCadaUno      = idioma.Nuevo3[int, string, string]("Up to %d files and %s in total; each file up to %s.", "Hasta %d archivos y %s en total; cada archivo, hasta %s.")
	EntregaATodoUnCambio      = t("Everything goes into the trunk as a single change, with the reason you write.", "Todo entra al tronco como un solo cambio, con el motivo que escribas.")
	EntregaASoloPropones      = t("You don’t write straight to the trunk here: this creates a proposal, which a project member has to merge.", "Aquí no entras directo al tronco: con esto se crea una propuesta, que un miembro del proyecto tiene que unir.")
	EntregaANoSubidos         = t("Files that couldn’t be uploaded", "Archivos que no se pudieron subir")
	EntregaAConfirmaSecretos  = t("These seem to hold secrets (keys, passwords or tokens). Check the ones you really want to upload.", "Parecen guardar secretos (claves, contraseñas o tokens). Marca los que de verdad quieres subir.")
	EntregaAConfirmaReemplazo = t("These already exist in the project. Check the ones you want to replace.", "Ya existen en el proyecto. Marca los que quieres reemplazar.")
	EntregaAArrastra          = t("Drag files or folders here", "Arrastra aquí archivos o carpetas")
	EntregaAElegirArchivos    = t("Choose files", "Elegir archivos")
	EntregaAElegirCarpeta     = t("Choose folder", "Elegir carpeta")
	EntregaANoSeSuben         = t(" These aren’t uploaded: ", " No se suben ")
	EntregaASeGeneran         = t(" (they’re generated again), ", " (se vuelven a generar), ")
	EntregaANiMin             = t(" or ", " ni ")
	EntregaADatosInternos     = t(" (internal data), or ", " (datos internos), ni ")
	EntregaADecideOrdenes     = t(" (it decides which commands the server runs).", " (decide qué órdenes ejecuta el servidor).")
	EntregaASinJS             = t("Without JavaScript you upload single files to this folder. To upload folders, turn JavaScript on.", "Sin JavaScript se suben archivos sueltos a esta carpeta. Para subir carpetas, activa JavaScript.")
	EntregaAUnaFrase          = t("One sentence saying why this goes in.", "Una frase que diga por qué entra esto.")
	EntregaAParaSiempre       = t("It stays in the project’s history forever, like the notes: it can’t be edited or deleted.", "Queda en la historia del proyecto para siempre, igual que las notas: no se puede editar ni borrar.")
	EntregaANotasOpcional     = t("Notes (optional)", "Notas (opcional)")
	EntregaAProponerRevision  = t("Propose for review", "Proponer para revisión")
	EntregaACancelarEnvio     = t("Cancel sending", "Cancelar el envío")
	EntregaAVolverCodigo      = t("Back to the code", "Volver al código")
	EntregaAElegirOtraVez     = t("Then choose the files again and send once more.", "Después vuelve a elegir los archivos y envía otra vez.")

	EntregaAQuitaloAdjunto     = t("Remove it: if it’s something to download, it works better as a release attachment.", "Quítalo: si es algo que se descarga, va mejor como adjunto de una versión.")
	EntregaASubidaDespacio     = t("the upload is arriving too slowly", "la subida llega demasiado despacio")
	EntregaAEntraronUno        = t("The files went into the trunk in a single change.", "Los archivos entraron al tronco en un solo cambio.")
	EntregaAAuditSubio         = t("Uploaded files from the web", "Subió archivos desde la web")
	EntregaACarpetaNoSeSube    = t("That folder isn’t uploaded from the browser.", "Esa carpeta no se sube desde el navegador.")
	EntregaACarpetaNoValida    = t("That folder isn’t valid", "Esa carpeta no es válida")
	EntregaASeleccionSigue     = t(" Your selection is still here.", " Tu selección sigue aquí.")
	EntregaARevisandoOtra      = t("The server is checking another list. Wait a few seconds: your selection is still here.", "El servidor está revisando otra lista. Espera unos segundos: tu selección sigue aquí.")
	EntregaAListaIlegible      = t("The list of files couldn’t be read.", "No se pudo leer la lista de archivos.")
	EntregaASonDemasiados      = idioma.Nuevo2[int, int]("That’s %d files and %d fit in one upload. Upload one subfolder at a time.", "Son %d archivos y caben %d en una subida. Sube una subcarpeta cada vez.")
	EntregaAPesaMaximo         = idioma.Nuevo3[string, string, string]("It’s %s and the maximum per file is %s. %s", "Pesa %s y el máximo por archivo es %s. %s")
	EntregaAEspacioSinMirar    = t("The space couldn’t be checked. Try again in a moment.", "No se pudo comprobar el espacio. Inténtalo de nuevo en un momento.")
	EntregaANadaPorque         = idioma.Nuevo1[string]("Nothing was uploaded: %s.", "No se subió nada: %s.")
	EntregaANoCabe             = idioma.Nuevo3[string, string, string]("It doesn’t fit: your upload takes %s and %s are free out of %s.", "No cabe: lo que subes ocupa %s y quedan %s libres de %s.")
	EntregaAPropuestaTuEspacio = t(" A proposal counts against your space, not the project’s: make room in Settings → Your work → Storage.", " Una propuesta cuenta en tu espacio, no en el del proyecto: haz sitio en Ajustes → Tu trabajo → Espacio.")
	EntregaADespacioCortada    = t("The upload was arriving too slowly and was cut off. Nothing was uploaded: try with a better connection or fewer files.", "La subida llegaba demasiado despacio y se cortó. No se subió nada: inténtalo con una conexión mejor o con menos archivos.")
	EntregaAPasaDeTamano       = idioma.Nuevo1[string]("The upload is over %s. Nothing was uploaded: remove files and try again.", "La subida pasa de %s. No se subió nada: quita archivos y prueba otra vez.")
	EntregaACortada            = t("The upload was cut off before finishing. Nothing was uploaded.", "La subida se cortó antes de terminar. No se subió nada.")
	EntregaAYNadaSubido        = idioma.Nuevo1[string]("%s Nothing was uploaded.", "%s No se subió nada.")
	EntregaARutasLargas        = t("The paths of these files are too long altogether. Nothing was uploaded.", "Las rutas de estos archivos juntas son demasiado largas. No se subió nada.")
	EntregaACaben              = idioma.Nuevo1[int]("%d files fit in one upload. Nothing was uploaded: upload one subfolder at a time.", "Caben %d archivos en una subida. No se subió nada: sube una subcarpeta cada vez.")
	EntregaAPesaMasDe          = idioma.Nuevo2[string, string]("It’s over %s, the maximum per file. %s", "Pesa más de %s, el máximo por archivo. %s")
	EntregaANoSePudoGuardar    = t("The server couldn’t save the files while you were uploading them. Nothing was uploaded.", "El servidor no pudo guardar los archivos mientras los subía. No se subió nada.")
	EntregaAPasanEnTotal       = idioma.Nuevo1[string]("The files are over %s in total. Nothing was uploaded: upload them in several goes.", "Los archivos pasan de %s en total. No se subió nada: súbelos en varias veces.")
	EntregaADemasiadosCampos   = t("The form has too many fields.", "El formulario trae demasiados campos.")
	EntregaACampoLargo         = t("A form field is too long.", "Un campo del formulario es demasiado largo.")
	EntregaARutaLarga          = t("There’s a path that’s too long. Nothing was uploaded.", "Hay una ruta demasiado larga. No se subió nada.")
	EntregaAPasanMaximo        = t("Some files are over the maximum. Nothing was uploaded.", "Hay archivos que pasan del máximo. No se subió nada.")
	EntregaACabeSinMirar       = t("It couldn’t be checked whether the upload fits. Nothing was uploaded: try again in a moment.", "No se pudo comprobar si cabe la subida. No se subió nada: inténtalo en un momento.")
	EntregaANoPudoLeerRevisar  = t("the server couldn’t read it to check it", "el servidor no pudo leerlo para revisarlo")
	EntregaAFormArchivos       = t("The form has to send files.", "El formulario tiene que enviar archivos.")
	EntregaAPropuestaAdmite    = idioma.Nuevo1[string]("A proposal takes up to %s in total. Upload fewer files at a time.", "Una propuesta admite hasta %s en total. Sube menos archivos a la vez.")
	EntregaASubidaEnMarcha     = t("You already have an upload running, or the server is receiving others. Wait a moment and try again.", "Ya tienes una subida en marcha, o el servidor está recibiendo otras. Espera un momento y vuelve a intentarlo.")
	EntregaANoPuedeRecibir     = t("The server can’t receive files right now.", "El servidor no puede recibir archivos ahora mismo.")
	EntregaASesionCerrada      = t("Your session closed while it was sending. Nothing was saved: sign in again.", "Tu sesión se cerró mientras se enviaba. No se guardó nada: entra de nuevo.")
	EntregaAProyectoFuera      = t("The project is no longer within your reach. Nothing was saved.", "El proyecto ya no está a tu alcance. No se guardó nada.")
	EntregaAProyectoArchivado  = t("The project was archived while it was sending and is read-only. Nothing was saved.", "El proyecto se archivó mientras se enviaba y es de solo lectura. No se guardó nada.")
	EntregaASinPermiso         = t("You no longer have permission to propose changes here. Nothing was saved.", "Ya no tienes permiso para proponer cambios aquí. No se guardó nada.")
	EntregaAParticipacion      = t("Whoever maintains this project limited your participation. Nothing was saved.", "Quien mantiene este proyecto limitó tu participación. No se guardó nada.")
	EntregaAYaNoDirecto        = t("You can no longer write straight to the trunk. Nothing was saved: reload the page to propose it.", "Ya no puedes escribir directo en el tronco. No se guardó nada: vuelve a cargar la página para proponerlo.")
	EntregaAEligeArchivo       = t("Choose at least one file to upload.", "Elige al menos un archivo para subir.")
	EntregaARutasNoSuben       = t("Some paths can’t be uploaded. Nothing was uploaded.", "Hay rutas que no se pueden subir. No se subió nada.")
	EntregaAClavesNoEntran     = t("There are key or password files, which jig doesn’t let in. Nothing was uploaded: remove them from the selection and upload again.", "Hay archivos de claves o contraseñas, que jig no deja entrar. No se subió nada: quítalos de la selección y vuelve a subir.")
	EntregaARevisionNoExiste   = idioma.Nuevo2[uint64, uint64]("@%d from the check doesn’t exist: the trunk is at @%d. Reload the page.", "El @%d de la revisión no existe: el tronco va en @%d. Vuelve a cargar la página.")
	EntregaACambioDespues      = idioma.Nuevo1[uint64]("It changed at @%d, after you checked the list.", "Cambió en @%d, después de que revisaras la lista.")
	EntregaARutasChocan        = t("Some paths clash with what’s already in the project. Nothing was uploaded.", "Hay rutas que chocan con lo que ya está en el proyecto. No se subió nada.")
	EntregaAAlguienCambio      = t("Someone changed those files while you were preparing the upload. Nothing was uploaded: check the list and upload again.", "Alguien cambió esos archivos mientras preparabas la subida. No se subió nada: revisa la lista y vuelve a subir.")
	EntregaAConfirmaAntes      = t("Confirm what gets replaced before uploading. Nothing was uploaded.", "Confirma lo que se reemplaza antes de subir. No se subió nada.")
	EntregaAParecenSecretos    = t("Some files seem to hold secrets. Nothing was uploaded: remove them or confirm that you want to upload them.", "Hay archivos que parecen guardar secretos. No se subió nada: quítalos o confirma que quieres subirlos.")
	EntregaANadaQueSubir       = t("There’s nothing to upload: the trunk already has exactly these files.", "No hay nada que subir: el tronco ya tiene exactamente estos archivos.")
	EntregaANoPudoLeer         = t("The server couldn’t read what you uploaded. Nothing was uploaded.", "El servidor no pudo leer lo que subiste. No se subió nada.")
	EntregaAPuedeTraerClaves   = idioma.Nuevo1[string]("It may contain keys: %s. Check that you want to upload it only if you know it has none.", "Puede traer claves: %s. Marca que lo quieres subir solo si sabes que no lleva ninguna.")
	EntregaAPorSuNombre        = t("Going by its name, it usually holds secrets.", "Por su nombre, suele guardar secretos.")
	EntregaAParecenClaves      = idioma.Nuevo2[string, int]("It seems to contain %s on line %d. If it’s real, remove it and change it: what goes into the history isn’t deleted.", "Parece traer %s en la línea %d. Si es de verdad, quítala y cámbiala: lo que entra en la historia no se borra.")
	EntregaAJigNoDeja          = t("jig doesn’t let these files in. Nothing was uploaded: remove them and upload again.", "jig no deja entrar estos archivos. No se subió nada: quítalos y vuelve a subir.")
	EntregaAJigBloquea         = t("jig blocks it for security. Remove it from the selection.", "jig lo bloquea por seguridad. Quítalo de la selección.")
	EntregaAJigSoloFuente      = t("jig only keeps source code and rejected these files. Nothing was uploaded: remove them and upload again.", "jig solo guarda código fuente y rechazó estos archivos. No se subió nada: quítalos y vuelve a subir.")
	EntregaAIgnoraArchivos     = t("The project ignores these files (.gitignore or .jigignore). Nothing was uploaded: remove them and upload again.", "El proyecto ignora estos archivos (.gitignore o .jigignore). No se subió nada: quítalos y vuelve a subir.")
	EntregaAProyectoIgnora     = t("The project ignores it.", "El proyecto lo ignora.")
	EntregaACambioEn           = idioma.Nuevo1[uint64]("It changed at @%d.", "Cambió en @%d.")
	EntregaACambioTronco       = t("It changed in the trunk.", "Cambió en el tronco.")
	EntregaAZonaRetuvo         = idioma.Nuevo1[string]("A protected zone held the upload: it’s waiting for an approval (%s). The trunk is unchanged.", "Una zona protegida retuvo la subida: espera una aprobación (%s). El tronco sigue como estaba.")
	EntregaAEntraron           = idioma.Nuevo1[string]("The files went into the trunk. %s", "Los archivos entraron al tronco. %s")
)
