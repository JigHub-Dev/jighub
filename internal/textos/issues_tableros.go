package textos

import (
	"fmt"

	"jighub/internal/idioma"
)

// Tablero de issues, hitos, hoja de ruta y automatizaciones.

// IssuesTErrMilestoneOrderMax y IssuesTErrMilestoneMoveMax dicen cuántas issues abiertas admite un hito para ordenarlas o
// pasarlas a otro.
func IssuesTErrMilestoneOrderMax(n int) idioma.Texto {
	return idioma.Nuevo(
		fmt.Sprintf("This milestone has too many open issues to sort them by hand (at most %d)", n),
		fmt.Sprintf("este hito tiene demasiadas issues abiertas para ordenarlas a mano (como mucho %d)", n))
}

func IssuesTErrMilestoneMoveMax(n int) idioma.Texto {
	return idioma.Nuevo(
		fmt.Sprintf("This milestone has too many open issues to move them at once (at most %d): move them in batches from the issue list", n),
		fmt.Sprintf("este hito tiene demasiadas issues abiertas para pasarlas de una vez (como mucho %d): muévelas en tandas desde la lista de issues", n))
}

// hitos_org.go
var (
	IssuesTErrMilestoneAction   = t("action is create, edit, close or reopen", "action es create, edit, close o reopen")
	IssuesTErrMilestoneProjects = t("Say which projects to create it in", "di en qué proyectos crearlo")
	IssuesTErrMilestoneNothing  = t("Say what to change: the new title, the description or the date", "di qué cambiar: el título nuevo, la descripción o la fecha")
)

// hito_cierre.go
var (
	IssuesTErrMilestoneMoveTo = t("Open issues move to another open milestone of the project, or are left without a milestone", "las abiertas pasan a otro hito abierto del proyecto, o se quedan sin hito")
)

// pagina_de_hito.go
var (
	IssuesTErrMilestoneMove = t("Unknown move: arriba, abajo, primero or ultimo", "movimiento desconocido: arriba, abajo, primero o ultimo")
)

// propiedades.templ
var (
	IssuesTColKind = t("Kind", "Clase")
)

var (
	IssuesTKindText = t("Text", "Texto")
)

// pagina_de_hito.templ
var (
	IssuesTGroupClosed = t("Closed", "Cerrados")
	IssuesTNoValue     = t("No value", "Sin valor")
)

var (
	IssuesTOurFault      = t("This is a problem on our side; try again.", "Es un fallo nuestro; inténtalo de nuevo.")
	IssuesTSlotLate      = t("overdue", "vencido")
	IssuesTSettingsTitle = idioma.Nuevo1[string]("%s settings", "Ajustes de %s")
)

var (
	IssuesTPointsOf = idioma.Nuevo2[string, string]("%s of %s", "%s de %s")
)

var (
	IssuesTClosedCount = idioma.NuevoPlural("%s closed", "%s closed", "%s cerrado", "%s cerrados")
	IssuesTTotal       = t("Total", "Total")
	IssuesTDay         = t("Day", "Día")
)

var (
	IssuesTFromTo = idioma.Nuevo2[string, string]("From %s to %s", "Del %s al %s")
)

var (
	IssuesTOptionalMark = t("(optional)", "(opcional)")
)

// Propuestas de un hito.
var (
	IssuesTProposalsOpen   = idioma.NuevoPlural("%s open", "%s open", "%s abierta", "%s abiertas")
	IssuesTProposalsMerged = idioma.NuevoPlural("%s merged", "%s merged", "%s unida", "%s unidas")
	IssuesTProposalsClosed = idioma.NuevoPlural("%s closed without merging", "%s closed without merging", "%s cerrada sin unir", "%s cerradas sin unir")
	IssuesTProposalMerged  = t("merged", "unida")
	IssuesTProposalClosed  = t("closed without merging", "cerrada sin unir")
	IssuesTProposalDraft   = t("draft", "borrador")
	IssuesTProposalOpen    = t("open", "abierta")
)

// hito_propuesta.templ
var (
	IssuesTProposals = t("Proposals", "Propuestas")
	IssuesTByAuthor  = idioma.Nuevo1[string]("by %s", "de %s")
	IssuesTSeeAll    = t("See all", "Ver todas")
)

// Propiedades de los proyectos de una organización.
var (
	IssuesTPropsTitle        = t("Properties", "Propiedades")
	IssuesTPropsIntro        = t("Your own data to classify projects and filter their list. Only members of the organization see it.", "Datos propios para clasificar los proyectos y filtrar su lista. Solo los ve quien es de la organización.")
	IssuesTNoProps           = t("There are none yet. For example, “team” as text or “criticality” as a list.", "Todavía no hay ninguna. Por ejemplo, «equipo» como texto o «criticidad» como lista.")
	IssuesTValuesPerLine     = t("Values, one per line", "Valores, uno por línea")
	IssuesTValuesHint        = t("A value you remove is deleted from the projects that had it.", "Un valor que quites se borra de los proyectos que lo tenían.")
	IssuesTFreeText          = t("Free text.", "De texto libre.")
	IssuesTDefaultValue      = t("Default value", "Valor por omisión")
	IssuesTDefaultHint       = t("New projects start with it. It does not change existing ones.", "Con él nacen los proyectos nuevos. No cambia los que ya hay.")
	IssuesTRequiredProp      = t("Required: it cannot be left empty when editing a project", "Obligatoria: no se puede dejar vacía al editar un proyecto")
	IssuesTDeleteX           = idioma.Nuevo1[string]("Delete %s", "Borrar %s")
	IssuesTConfirmDeleteProp = t("The property and its value in every project are deleted. Delete it?", "Se borra la propiedad y su valor en todos los proyectos. ¿Borrarla?")
	IssuesTNewProp           = t("New property", "Nueva propiedad")
	IssuesTValueList         = t("List of values", "Lista de valores")
	IssuesTListValuesPerLine = t("List values, one per line", "Valores de la lista, uno por línea")
	IssuesTListOnly          = t("Only for list properties.", "Solo para las de lista.")
	IssuesTDefaultHintList   = t("New projects start with it. For a list, one of its values.", "Con él nacen los proyectos nuevos. En una lista, uno de sus valores.")
	IssuesTCreateProp        = t("Create property", "Crear propiedad")
	IssuesTProjectPropsIntro = idioma.Nuevo1[string]("Properties of this project in %s. Only members of the organization see them.", "Propiedades de este proyecto en %s. Solo las ve quien es de la organización.")
	IssuesTNoOrgProps        = t("The organization has not defined any. Owners create them in Organization → General → Advanced → Properties.", "La organización no ha definido ninguna. Las crea quien es dueño, en Organización → General → Avanzado → Propiedades.")
	IssuesTRequiredHint      = t("Required.", "Obligatoria.")
)

// Hitos de una organización.
var (
	IssuesTMilestonesOf           = idioma.Nuevo1[string]("%s milestones", "Hitos de %s")
	IssuesTOrgMilestonesIntro     = t("Milestones with the same name across its projects, together. Only projects you can read appear.", "Los hitos de sus proyectos que se llaman igual, juntos. Solo salen los proyectos que puedes leer.")
	IssuesTViewOpen               = t("View open", "Ver los abiertos")
	IssuesTViewClosed             = t("View closed", "Ver los cerrados")
	IssuesTRoadmap                = t("Roadmap", "Hoja de ruta")
	IssuesTNoClosedMilestones     = t("No closed milestones", "No hay hitos cerrados")
	IssuesTNoClosedMilestonesHelp = t("They appear here once closed in every project that has them.", "Aquí aparecen cuando se cierran en todos los proyectos que los tienen.")
	IssuesTNoOpenMilestones       = t("No open milestones", "No hay hitos abiertos")
	IssuesTNoOpenMilestonesHelp   = t("A milestone with the same title in several projects shows up here as one.", "Un hito con el mismo título en varios proyectos se ve aquí como uno.")
	IssuesTTooManyProjects        = t("There are more projects than fit here.", "Hay más proyectos de los que caben aquí.")
	IssuesTNewOrgMilestone        = t("New milestone in several projects", "Nuevo hito en varios proyectos")
	IssuesTCreateInChecked        = t("Create in the selected ones", "Crear en los marcados")
	IssuesTClosedPill             = t("closed", "cerrado")
	IssuesTDatesDiffer            = t("with different dates", "con fechas distintas")
	IssuesTProgressOf             = idioma.Nuevo1[string]("Progress of %s", "Avance de %s")
	IssuesTOpenCount              = idioma.NuevoPlural("%s open", "%s open", "%s abierto", "%s abiertos")
	IssuesTReopenAll              = t("Reopen in all", "Reabrir en todos")
	IssuesTConfirmCloseAll        = idioma.Nuevo1[string]("Close “%s” in all the projects you can change?", "¿Cerrar «%s» en todos los proyectos que puedes cambiar?")
	IssuesTCloseAll               = t("Close in all", "Cerrar en todos")
	IssuesTDateOf                 = idioma.Nuevo1[string]("Date of %s", "Fecha de %s")
	IssuesTSetDateAll             = t("Set the date in all", "Poner la fecha en todos")
)

// Hoja de ruta.
var (
	IssuesTRoadmapIntro     = t("Milestones over time and what went into each release.", "Los hitos en el tiempo y lo que entró en cada versión.")
	IssuesTOnlyReadable     = t("Only projects you can read appear.", "Solo salen los proyectos que puedes leer.")
	IssuesTIssuesOffRoadmap = t("This project has issues turned off: only its releases appear here.", "Este proyecto tiene los issues apagados: aquí salen solo sus versiones.")
	IssuesTMilestones       = t("Milestones", "Hitos")
	IssuesTReleases         = t("Releases", "Versiones")
	IssuesTEmptyRoadmap     = t("Nothing on the timeline yet", "Todavía no hay nada en el tiempo")
	IssuesTEmptyRoadmapHelp = t("Milestones, with their date and progress, and published releases appear here.", "Aquí aparecen los hitos, con su fecha y su avance, y las versiones publicadas.")
	IssuesTOverdue          = t("Overdue", "Vencidos")
	IssuesTOnTrunk          = t("On trunk, not released", "En el tronco, sin versión")
	IssuesTSince            = idioma.Nuevo1[string]("Since %s", "Desde %s")
	IssuesTSinceLower       = idioma.Nuevo1[string]("since %s", "desde %s")
	IssuesTChanges          = idioma.NuevoPlural("%s change", "%s changes", "%s cambio", "%s cambios")
	IssuesTTasks            = idioma.NuevoPlural("%s task", "%s tasks", "%s tarea", "%s tareas")
	IssuesTComingIn         = idioma.Nuevo1[string]("Due in %s", "Para %s")
	IssuesTNoDate           = t("No date", "Sin fecha")
	IssuesTDeliveredIn      = idioma.Nuevo1[string]("Delivered in %s", "Entregado en %s")
	IssuesTRoadmapTruncated = t("There is more than fits: the latest of each project is shown. The rest is on its milestone and release pages.", "Hay más de lo que cabe: se muestra lo más reciente de cada proyecto. El resto está en sus páginas de hitos y de versiones.")
	IssuesTReleasedAs       = idioma.Nuevo1[string]("released as %s", "publicado como %s")
	IssuesTAtThisPace       = idioma.Nuevo1[string]("at the current pace, %s", "al ritmo actual, %s")
	IssuesTWontMakeIt       = t("will be late", "no llega")
	IssuesTPrerelease       = t("pre-release", "preliminar")
	IssuesTAndMore          = idioma.Nuevo1[int]("and %d more", "y %d más")
)

// Página de un hito.
var (
	IssuesTEditMilestone     = t("Edit milestone", "Editar el hito")
	IssuesTProgress          = t("Progress", "Avance")
	IssuesTIssuesClosedTotal = idioma.NuevoPlural("%s issue closed", "%s issues closed", "%s issue cerrada", "%s issues cerradas")
	IssuesTForecast          = idioma.Nuevo1[string]("At the pace of the last four weeks, nothing would be left open by %s.", "Al ritmo de las últimas cuatro semanas quedaría sin abiertas el %s.")
	IssuesTWontMakeDate      = t("will miss the date", "no llega a la fecha")
	IssuesTWhenClosing       = idioma.Nuevo1[int]("When closing the milestone, what is open (%d)", "Al cerrar el hito, lo abierto (%d)")
	IssuesTStayHere          = t("stays in this milestone", "se queda en este hito")
	IssuesTLeaveNone         = t("is left without a milestone", "se queda sin hito")
	IssuesTMoveTo            = idioma.Nuevo1[string]("moves to “%s”", "pasa a «%s»")
	IssuesTCloseMilestone    = t("Close milestone", "Cerrar el hito")
	IssuesTMilestoneIssues   = t("Milestone issues", "Issues del hito")
	IssuesTOpenTab           = idioma.Nuevo1[int]("Open (%d)", "Abiertas (%d)")
	IssuesTClosedTab         = idioma.Nuevo1[int]("Closed (%d)", "Cerradas (%d)")
	IssuesTNothingClosed     = t("Nothing closed yet", "Nada cerrado todavía")
	IssuesTNothingClosedHelp = t("Issues of this milestone show up here once closed.", "Las issues del hito que se cierren salen aquí.")
	IssuesTNoOpenIssues      = t("No open issues", "Sin issues abiertas")
	IssuesTNoOpenIssuesHelp  = t("An issue joins the milestone from its page or from the list, with “Set milestone”.", "Una issue entra en el hito desde su ficha o desde la lista, con «Poner hito».")
	IssuesTTooManyToOrder    = t("There are too many open issues to sort them by hand: they are listed by number, with those already sorted first.", "Hay demasiadas issues abiertas para ordenarlas a mano: salen por número, con las ya ordenadas primero.")
	IssuesTOpenedBy          = t("opened by", "abierta por")
	IssuesTIssuePages        = t("Pages of milestone issues", "Páginas de issues del hito")
	IssuesTPrevious          = t("Previous", "Anteriores")
	IssuesTNextPage          = t("Next", "Siguientes")
	IssuesTMoveNumber        = idioma.Nuevo1[int]("Move #%d", "Mover #%d")
	IssuesTUpNumber          = idioma.Nuevo1[int]("Move up #%d", "Subir #%d")
	IssuesTDownNumber        = idioma.Nuevo1[int]("Move down #%d", "Bajar #%d")
	IssuesTToTop             = t("To top", "Al principio")
	IssuesTToBottom          = t("To bottom", "Al final")
	IssuesTOpenDeps          = t("Open dependencies", "Dependencias abiertas")
	IssuesTDepDrawing        = t("Drawing of the dependencies; the list below says the same", "Dibujo de las dependencias; la lista de debajo dice lo mismo")
	IssuesTCanStartNow       = t("Can start now", "Se puede empezar ya")
	IssuesTStep              = idioma.Nuevo1[int]("Step %d", "Paso %d")
	IssuesTInMilestone       = t("in this milestone", "del hito")
	IssuesTWaitsFor          = t("waits for", "espera a")
	IssuesTMapIncomplete     = t("There are more dependencies than are checked: the map is incomplete.", "Hay más dependencias de las que se miran: el mapa está incompleto.")
	IssuesTChartCaption      = t("Solid line: closed. Dashed line: total. It counts the issues the milestone has today, by the day they were opened and closed.", "Línea llena: cerradas. Línea a trazos: total. Cuenta las issues que hoy tiene el hito, por el día en que se abrieron y se cerraron.")
	IssuesTSeeNumbers        = t("See the numbers", "Ver los números")
)

// Fechas, puntos y gráfica de un hito.
var (
	IssuesTWasDue          = idioma.Nuevo1[string]("was due %s", "venció el %s")
	IssuesTDueToday        = t("(today)", "(hoy)")
	IssuesTDaysLeft        = idioma.NuevoPlural("(%s day left)", "(%s days left)", "(%s día más)", "(%s días más)")
	IssuesTDaysAgo         = idioma.NuevoPlural("(%s day ago)", "(%s days ago)", "(hace %s día)", "(hace %s días)")
	IssuesTPointsProgress  = idioma.Nuevo2[int, int]("%d of %d points", "%d de %d puntos")
	IssuesTOpenUnestimated = idioma.NuevoPlural("%s open issue without estimate", "%s open issues without estimate", "%s abierta sin estimar", "%s abiertas sin estimar")
	IssuesTChartSummary    = idioma.Nuevo3[string, int, int]("%s: %d closed out of %d.", "%s: %d cerradas de %d.")
)

// Página de un hito: la petición (internal/web/pagina_de_hito.go).
var (
	IssuesTReadMilestoneFail  = t("We couldn’t read the milestone", "No pudimos leer el hito")
	IssuesTReadDepsFail       = t("We couldn’t read the milestone’s dependencies", "No pudimos leer las dependencias del hito")
	IssuesTReadProposalsFail  = t("We couldn’t read the milestone’s proposals", "No pudimos leer las propuestas del hito")
	IssuesTReadMilestonesFail = t("We couldn’t read the milestones", "No pudimos leer los hitos")
	IssuesTSaveOrderFail      = t("We couldn’t save the order", "No pudimos guardar el orden")
)

// Automatizaciones: lo que escribe la pantalla.
var (
	IssuesTWhenLabeled      = t("Gets a label", "Le ponen una etiqueta")
	IssuesTWhenOpened       = t("Is opened", "Se abre")
	IssuesTWhenFixed        = t("A change that fixes it lands", "Entra un cambio que lo arregla")
	IssuesTWhenClosed       = t("Is closed", "Se cierra")
	IssuesTKindAssign       = t("Assign", "Asignar")
	IssuesTKindAssignHelp   = t("When an issue is opened, labeled, fixed or closed, assign it to a person or an agent.", "Cuando un issue se abre, se etiqueta, se arregla o se cierra, asignarlo a una persona o un agente.")
	IssuesTKindAddLabel     = t("Add a label", "Etiquetar")
	IssuesTKindAddLabelHelp = t("When an issue is opened, labeled, fixed or closed, add a label to it.", "Cuando un issue se abre, se etiqueta, se arregla o se cierra, ponerle una etiqueta.")
	IssuesTKindNotify       = t("Notify about stalled issues", "Avisar de lo parado")
	IssuesTKindNotifyHelp   = t("When an issue has had no activity for some days, notify its assignees.", "Cuando un issue lleva días sin actividad, avisar a sus asignados.")
	IssuesTKindUnassign     = t("Release stalled issues", "Soltar lo parado")
	IssuesTKindUnassignHelp = t("When an issue has had no activity for some days, remove the assigned agents so another can take it.", "Cuando un issue lleva días sin actividad, quitar a los agentes asignados para que otro lo tome.")
	IssuesTKindQueue        = t("Give to agents", "Dar a los agentes")
	IssuesTKindQueueHelp    = t("When a person adds a label to it, put it in the agent queue.", "Cuando una persona le pone una etiqueta, ponerlo en la cola de agentes.")
	IssuesTKindDue          = t("Set a due date", "Poner plazo")
	IssuesTKindDueHelp      = t("When an issue is opened or labeled, give it a due date a few days out.", "Cuando un issue se abre o se etiqueta, ponerle fecha límite a unos días.")
	IssuesTPause            = t("Pause", "Pausar")
	IssuesTTurnOnRule       = t("Turn on", "Encender")
	IssuesTButtonName       = idioma.Nuevo3[string, string, string]("%s: when %s. %s", "%s: cuando %s. %s")
	IssuesTRunDone          = t("Done", "Hecho")
	IssuesTRunPending       = t("Not finished", "Sin terminar")
	IssuesTRunFailed        = idioma.Nuevo1[string]("It failed. %s", "No se pudo. %s")
	IssuesTRunGone          = t("It failed: the issue is gone.", "No se pudo: el issue ya no está.")
	IssuesTMoreThan         = idioma.Nuevo1[string]("more than %s", "más de %s")
	IssuesTPrevLabeledNone  = t("There are no open issues with that label today. The rule acts on labels added from the moment you save it.", "Hoy no hay issues abiertos con esa etiqueta. La regla actúa con las etiquetas que se pongan desde que la guardes.")
	IssuesTPrevLabeledOne   = t("1 open issue has that label today. The rule leaves it alone: it acts on labels added from the moment you save it.", "Hoy coincide 1 issue abierto con esa etiqueta. La regla no lo toca: actúa con las etiquetas que se pongan desde que la guardes.")
	IssuesTPrevLabeledMany  = idioma.Nuevo2[string, string]("%s open %s have that label today. The rule leaves them alone: it acts on labels added from the moment you save it.", "Hoy coinciden %s %s abiertos con esa etiqueta. La regla no los toca: actúa con las etiquetas que se pongan desde que la guardes.")
	IssuesTPrevOpened       = idioma.Nuevo2[string, string]("Opened in the last 30 days: %s %s. The rule only counts those opened from the moment you save it.", "Abiertos en los últimos 30 días: %s %s. La regla solo cuenta los que se abran desde que la guardes.")
	IssuesTPrevFixed        = idioma.Nuevo2[string, string]("Fixed in the last 30 days: %s %s. The rule only counts fixes that land from the moment you save it.", "Arreglados en los últimos 30 días: %s %s. La regla solo cuenta los arreglos que entren desde que la guardes.")
	IssuesTPrevClosed       = idioma.Nuevo2[string, string]("Closed in the last 30 days: %s %s. The rule only counts closes from the moment you save it.", "Cerrados en los últimos 30 días: %s %s. La regla solo cuenta los cierres desde que la guardes.")
	IssuesTPrevUnassign     = idioma.Nuevo3[string, string, int]("Stalled today with an agent assigned: %s %s. Saving the rule removes the agent from these too, up to %d per hour.", "Parados hoy con un agente asignado: %s %s. Al guardarla lo quitará también en estos, hasta %d por hora.")
	IssuesTPrevUnassignNone = idioma.Nuevo3[string, string, int]("Stalled today with an agent assigned: %s %s. Saving the rule removes the agent from those that reach that age, up to %d per hour.", "Parados hoy con un agente asignado: %s %s. Al guardarla lo quitará en los que lleguen a ese plazo, hasta %d por hora.")
	IssuesTPrevUnassignOne  = idioma.Nuevo3[string, string, int]("Stalled today with an agent assigned: %s %s. Saving the rule removes the agent from that one too, up to %d per hour.", "Parados hoy con un agente asignado: %s %s. Al guardarla lo quitará también en ese, hasta %d por hora.")
	IssuesTPrevNotify       = idioma.Nuevo3[string, string, int]("Stalled today: %s %s. Saving the rule notifies about these too, up to %d per hour.", "Parados hoy: %s %s. Al guardarla avisará también de estos, hasta %d por hora.")
	IssuesTPrevNotifyNone   = idioma.Nuevo3[string, string, int]("Stalled today: %s %s. Saving the rule notifies about those that reach that age, up to %d per hour.", "Parados hoy: %s %s. Al guardarla avisará de los que lleguen a ese plazo, hasta %d por hora.")
	IssuesTPrevNotifyOne    = idioma.Nuevo3[string, string, int]("Stalled today: %s %s. Saving the rule notifies about that one too, up to %d per hour.", "Parados hoy: %s %s. Al guardarla avisará también de ese, hasta %d por hora.")
)

// Automatizaciones: la petición (internal/web/automatizaciones.go).
var (
	IssuesTAutomations         = t("Automations", "Automatizaciones")
	IssuesTReadAutomationsFail = t("Couldn’t read the automations", "No se pudieron leer las automatizaciones")
	IssuesTPreviewFail         = t("Couldn’t work out what it affects", "No se pudo calcular a qué afecta")
	IssuesTWhenThen            = idioma.Nuevo2[string, string]("When %s, %s", "Cuando %s, %s")
	IssuesTDeletedRule         = t("Deleted rule", "Regla borrada")
	IssuesTRuleCreated         = t("Rule created: jighub applies it from now on.", "Regla creada: jighub la aplica a partir de ahora.")
	IssuesTRulePaused          = t("Rule paused.", "Regla pausada.")
	IssuesTRuleAlreadyOff      = t("The rule was already off.", "La regla ya estaba apagada.")
	IssuesTRuleOn              = t("Rule turned on under your name.", "Regla encendida a tu nombre.")
	IssuesTRuleAlreadyOn       = t("The rule was already on: nothing changed.", "La regla ya estaba encendida: no ha cambiado nada.")
	IssuesTRuleDeleted         = t("Rule deleted.", "Regla borrada.")
)

// Automatizaciones: la pantalla.
var (
	IssuesTYourRole          = idioma.Nuevo1[string]("Your role here: %s.", "Tu rol aquí: %s.")
	IssuesTRules             = t("Rules", "Reglas")
	IssuesTRulesIntro        = t("jighub applies them every minute, and checks stalled issues every hour. None runs code or can trigger another.", "jighub las aplica cada minuto y lo parado, cada hora. Ninguna ejecuta código ni puede disparar otra.")
	IssuesTHowTheyWork       = t("How they work", "Cómo funcionan")
	IssuesTRecurringIssues   = t("Recurring issues", "Issues que se repiten")
	IssuesTRecurringHelp     = t("a new one every week or every month.", "uno nuevo cada semana o cada mes.")
	IssuesTNoRules           = t("No rules yet", "Todavía no hay reglas")
	IssuesTNoRulesHelp       = t("Choose below what you want jighub to do for you with issues.", "Elige abajo qué quieres que jighub haga por ti con los issues.")
	IssuesTNewRule           = t("New rule", "Nueva regla")
	IssuesTRulesFull         = idioma.Nuevo1[int]("There are already %d rules, which is the maximum. Delete one to create another.", "Ya hay %d reglas, que es el máximo. Borra una para crear otra.")
	IssuesTChooseX           = idioma.Nuevo1[string]("Choose: %s", "Elegir: %s")
	IssuesTChoose            = t("Choose", "Elegir")
	IssuesTWhatTheyDid       = t("What they have done", "Lo que han hecho")
	IssuesTNothingYet        = t("Nothing yet. Each action shows up here, with its issue and result, for 90 days.", "Todavía nada. Aquí aparece cada acción, con su issue y su resultado, durante 90 días.")
	IssuesTColWhen           = t("When", "Cuándo")
	IssuesTRule              = t("Rule", "Regla")
	IssuesTResult            = t("Result", "Resultado")
	IssuesTWhenX             = idioma.Nuevo1[string]("When %s", "Cuando %s")
	IssuesTWasOwnedBy        = idioma.Nuevo1[string]("It was %s’s. If you turn it on, it will run with your permissions.", "Era de %s. Si la enciendes, actuará con tus permisos.")
	IssuesTRunsAsLimited     = idioma.Nuevo1[string]("Runs with the permissions of %s, limited to those of the token it was saved with.", "Actúa con los permisos de %s, limitados a los del token con el que se guardó.")
	IssuesTRunsAs            = idioma.Nuevo1[string]("Runs with the permissions of %s.", "Actúa con los permisos de %s.")
	IssuesTActive            = t("Active", "Activa")
	IssuesTTurnedItselfOff   = t("Turned itself off", "Apagada sola")
	IssuesTPaused            = t("Paused", "Pausada")
	IssuesTHourlyCap         = t("At the hourly limit", "En el tope por hora")
	IssuesTConfirmDeleteRule = t("The rule is deleted. What it already did stays in the log. Continue?", "Se borra la regla. Lo que ya hizo se queda en el registro. ¿Continuar?")
	IssuesTOtherKind         = t("Choose another kind of rule", "Elegir otra clase de regla")
	IssuesTNoLabelsYet       = t("This project has no labels.", "Este proyecto no tiene etiquetas.")
	IssuesTCreateFirst       = t("Create the first one", "Crea la primera")
	IssuesTWhenAnIssue       = t("When an issue", "Cuando un issue")
	IssuesTWhenLabelAdded    = t("When this label is added", "Cuando le pongan la etiqueta")
	IssuesTOnlyIfLabeled     = t("Only applies if you chose “Gets a label” above.", "Solo cuenta si arriba elegiste «Le ponen una etiqueta».")
	IssuesTDaysToDue         = t("Days until due", "Días de plazo")
	IssuesTDaysToDueHelp     = t("Set as the due date of issues that do not have one.", "Se pone como fecha límite a lo que no tenga una.")
	IssuesTQueueHelp         = t("It only enters if the label was added by a person who can order the queue.", "Solo entra si la etiqueta la puso una persona que puede ordenar la cola.")
	IssuesTQueuePriority     = t("Priority in the queue", "Prioridad en la cola")
	IssuesTPrioNormal        = t("Normal", "Normal")
	IssuesTPrioHigh          = t("High", "Alta")
	IssuesTPrioLow           = t("Low", "Baja")
	IssuesTAddTheLabel       = t("Add the label", "Ponerle la etiqueta")
	IssuesTAddLabelHelp      = t("A label added by a rule does not trigger another rule.", "La etiqueta que pone una regla no dispara otra regla.")
	IssuesTAssignTo          = t("Assign to", "Asignar a")
	IssuesTAssignToHelp      = t("A person or agent with access to the project or taking part in it.", "Una persona o un agente con acceso o que participe en el proyecto.")
	IssuesTInactiveDays      = t("Days without activity", "Días sin actividad")
	IssuesTReleaseHelp       = t("Agents are removed, not people. What someone has taken from the queue is left alone.", "Se quita a los agentes, no a las personas. Lo que alguien tiene tomado de la cola no se toca.")
	IssuesTNotifyHelp        = t("Notifies the assignees in their inbox; if there are none, you. Once per stall, no email.", "Avisa en la bandeja a los asignados; si no hay, a ti. Una vez por cada parada, sin correo.")
	IssuesTSeeAffected       = t("See what it would affect", "Ver a qué afectaría")
	IssuesTFirstShown        = idioma.Nuevo1[int]("Showing the first %d.", "Se enseñan los primeros %d.")
	IssuesTCreateRule        = t("Create rule", "Crear regla")
)

// Cambiar un hito en varios proyectos (internal/roadmap).
var (
	IssuesTIssuesOffHere       = t("Issues are turned off.", "Tiene apagados los issues.")
	IssuesTNoSuchMilestone     = t("It has no milestone with that title.", "No tiene un hito con ese título.")
	IssuesTMilestoneNotChanged = t("The milestone could not be changed: it may be a write limit; try again later.", "No se pudo cambiar el hito: puede ser un límite de escritura; vuelve a intentarlo más tarde.")
)

// Hitos de una organización: la petición (internal/web/hitos_org.go).
var (
	IssuesTReadFormFail           = t("We couldn’t read the form", "No pudimos leer el formulario")
	IssuesTCannotChangeMilestones = t("You cannot change the milestones of those projects.", "No puedes cambiar los hitos de esos proyectos.")
	IssuesTDoneInProjects         = idioma.NuevoPlural("Done in %s project.", "Done in %s projects.", "Hecho en %s proyecto.", "Hecho en %s proyectos.")
	IssuesTFailedIn               = idioma.Nuevo1[string]("Failed in %s", "No se pudo en %s")
)

// Hoja de ruta: la petición (internal/web/hoja_de_ruta.go).
var (
	IssuesTReadRoadmapFail = t("We couldn’t read the roadmap", "No pudimos leer la hoja de ruta")
	IssuesTRoadmapOf       = idioma.Nuevo1[string]("%s roadmap", "Hoja de ruta de %s")
)

// Vencimiento de un hito.
var (
	IssuesTExpiresOn = idioma.Nuevo1[string]("due %s", "vence el %s")
)
