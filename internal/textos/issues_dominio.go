package textos

import (
	"context"
	"errors"

	"jighub/internal/idioma"
)

// Los textos y errores de issues, etiquetas y filtro de contenido que la web enseña (internal/issues, labels, filtro).

var (
	issuesEEN = idioma.Con(context.Background(), string(idioma.EN))
	issuesEES = idioma.Con(context.Background(), string(idioma.ES))
)

// IssuesEFrase es una frase con datos que se guarda para decirla después en el idioma de quien mira.
type IssuesEFrase func(context.Context) string

// IssuesEEspanol es el contexto con que se dice en español lo que va a la API, a `jh` y a los registros.
func IssuesEEspanol() context.Context { return issuesEES }

// String es la frase en español, que es lo que leen la API, `jh` y los registros.
func (f IssuesEFrase) String() string { return f(issuesEES) }

// IssuesEEnEspanol son las frases en español, para quien no sabe de idiomas.
func IssuesEEnEspanol(list []IssuesEFrase) []string {
	if list == nil {
		return nil
	}
	out := make([]string, len(list))
	for k, f := range list {
		out[k] = f.String()
	}
	return out
}

// IssuesEDetalle es un error con datos: Error() sigue dando el español de siempre y Mensaje(ctx) lo dice en el idioma de quien
// mira. errors.Is y errors.As llegan hasta Causa.
type IssuesEDetalle struct {
	Causa error
	Frase IssuesEFrase
}

func (e *IssuesEDetalle) Error() string                      { return e.Frase.String() }
func (e *IssuesEDetalle) Mensaje(ctx context.Context) string { return e.Frase(ctx) }
func (e *IssuesEDetalle) Is(target error) bool               { return errors.Is(e.Causa, target) }

// As no deja llegar a la traducción de Causa: quien solo mire Texto() la enseñaría sin el detalle.
func (e *IssuesEDetalle) As(target any) bool {
	if _, sinDetalle := target.(*interface{ Texto() idioma.Texto }); sinDetalle {
		return false
	}
	return errors.As(e.Causa, target)
}

// IssuesEMensaje es idioma.Mensaje que además sabe decir los errores con datos (IssuesEDetalle y los tipos con Mensaje).
func IssuesEMensaje(ctx context.Context, err error) string {
	if idioma.Actual(ctx) == idioma.ES {
		return err.Error() // con lo que lleve envuelto, que la traducción de un centinela no dice
	}
	var con interface{ Mensaje(context.Context) string }
	if errors.As(err, &con) {
		return con.Mensaje(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

// IssuesEFijo es un texto cuyos datos son constantes del programa: se arma una vez, al arrancar.
func IssuesEFijo(f IssuesEFrase) idioma.Texto { return idioma.Nuevo(f(issuesEEN), f(issuesEES)) }

// Etiquetas (internal/labels).
var (
	IssuesEEtqNombre         = t("the name must be 1 to 50 characters long and cannot contain quotes, commas or line breaks", "el nombre debe tener entre 1 y 50 caracteres y no puede llevar comillas, comas ni saltos de línea")
	IssuesEEtqColor          = t("the color must be a six-digit hexadecimal value, for example 2563eb", "el color debe ser un valor hexadecimal de seis cifras, por ejemplo 2563eb")
	IssuesEEtqDesc           = t("the description takes up to 200 characters", "la descripción admite hasta 200 caracteres")
	IssuesEEtqRepetida       = t("there is already a label with that name", "ya hay una etiqueta con ese nombre")
	IssuesEEtqNoExiste       = t("that label does not exist in this project", "esa etiqueta no existe en este proyecto")
	IssuesEEtqRenombrar      = t("renaming a label is up to a project maintainer (Maintainer role and `project.settings`); you can change its color and description", "cambiar el nombre de una etiqueta es de quien mantiene el proyecto (rol Mantenedor y `project.settings`); puedes cambiar su color y su descripción")
	IssuesEEtqTapar          = t("that name belongs to a label in the organization's set: overriding it in the project is up to a maintainer (Maintainer role and `project.settings`); use the inherited one or another name", "ese nombre es de una etiqueta del juego de la organización: taparla en el proyecto es de quien lo mantiene (rol Mantenedor y `project.settings`); usa la heredada u otro nombre")
	IssuesEEtqFusionMisma    = t("choose a target label other than the one you are merging", "elige como destino una etiqueta distinta de la que fusionas")
	IssuesEEtqFusionHeredada = t("organization labels are shared by all its projects: only project labels can be merged", "las etiquetas de la organización las comparten todos sus proyectos: solo se fusionan las del proyecto")
	IssuesEEtqFusionRecuento = t("the usage count is not the one you confirmed: review the merge again", "el recuento de usos no es el que confirmaste: revisa la fusión otra vez")
	IssuesEEtqFusionPersona  = t("merging labels cannot be undone and is done by a person: ask your responsible to do it, or delete the extra one, which can be restored", "fusionar etiquetas no se deshace y lo hace una persona: pídeselo a quien responde por ti, o borra la que sobra, que se puede recuperar")
	IssuesEEtqJuegoRepetida  = idioma.Nuevo1[string]("the label “%s” is repeated", "la etiqueta «%s» está repetida")
	IssuesEEtqJuegoLinea     = idioma.Nuevo2[int, string]("line %d: %s", "línea %d: %s")
	IssuesEEtqJuegoTope      = idioma.Nuevo1[int]("the set takes %d labels at most", "el juego admite %d etiquetas como mucho")
	IssuesEEtqConNombre      = idioma.Nuevo2[string, string]("%s: “%s”", "%s: «%s»")
)

// Issues, hitos y conversación.
var (
	IssuesENoExiste         = t("that issue does not exist", "ese issue no existe")
	IssuesETitulo           = t("the title must be 1 to 200 characters long", "el título debe tener entre 1 y 200 caracteres")
	IssuesEMotivoCierre     = t("unknown close reason: resolved, not_planned or duplicate", "motivo de cierre desconocido: resuelto, no-se-hara o duplicado")
	IssuesEDuplicado        = t("a duplicate must say which issue (#N) it is a copy of", "un duplicado debe indicar de qué issue (#N) es copia")
	IssuesEDuplicadoEste    = idioma.Nuevo2[string, int]("%s: #%d is this one", "%s: el #%d es este mismo")
	IssuesEDuplicadoFalta   = idioma.Nuevo2[string, int]("%s: #%d does not exist in this project", "%s: el #%d no existe en este proyecto")
	IssuesEAsignado         = t("no person or agent with that name takes part in the project or has access to it", "no encontré a esa persona o agente entre quienes participan en el proyecto o tienen acceso")
	IssuesENombreAgente     = t("invalid agent name", "nombre de agente no válido")
	IssuesEHito             = t("that milestone does not exist", "ese hito no existe")
	IssuesEImportando       = t("issues from another installation are being imported into this project: wait until it finishes", "se están trayendo los issues de otra instalación a este proyecto: espera a que termine")
	IssuesEHitoFecha        = t("the milestone date is not valid: use YYYY-MM-DD", "la fecha del hito no se entiende: usa AAAA-MM-DD")
	IssuesEHitoTitulo       = t("the milestone title must be 1 to 80 characters long and cannot contain quotes or commas", "el título del hito debe tener entre 1 y 80 caracteres y no puede llevar comillas ni comas")
	IssuesEHitoRepetido     = t("there is already a milestone with that title", "ya hay un hito con ese título")
	IssuesEBloqueada        = t("the conversation is locked", "la conversación está bloqueada")
	IssuesEEstado           = t("the issue is not in a state that allows this", "el issue no está en un estado que lo permita")
	IssuesETipoFijo         = t("unknown kind: issue, pregunta (question) or idea", "tipo desconocido: issue, pregunta o idea")
	IssuesEColumna          = t("unknown column: todo, doing or review", "columna desconocida: todo, doing o review")
	IssuesEMotivoBloqueo    = t("unknown lock reason", "motivo de bloqueo desconocido")
	IssuesEApagados         = t("issues are turned off in this project: whoever administers it can turn them on in Settings → General → Advanced → Sections", "los issues de este proyecto están apagados: quien lo administra los enciende en Ajustes → General → Avanzado → Secciones")
	IssuesEDesbloqueoAgente = t("unlocking a locked conversation is moderation and is done by a person", "abrir una conversación bloqueada es moderar y lo hace una persona")
	IssuesEResuelto         = t("resolved", "resuelto")
	IssuesENoSeHara         = t("not planned", "no se hará")
	IssuesEEsDuplicado      = t("duplicate", "duplicado")
	IssuesEFijados          = t("the project already has 3 pinned issues: unpin one before pinning another", "el proyecto ya tiene 3 issues fijados: desfija uno antes de fijar otro")
	IssuesEOrden            = t("the order can only name sub-issues of this issue, each one once", "el orden solo nombra sub-issues de este issue, cada uno una vez")
	IssuesEFechaLimite      = t("the due date is a day in YYYY-MM-DD form", "issues: la fecha límite es un día AAAA-MM-DD")
	IssuesETituloActual     = t("that is the current title: change it first and then delete the previous one", "ese es el título actual: cámbialo primero y después elimina el anterior")
	IssuesENumero           = t("type the issue number, for example #7", "escribe el número del issue, por ejemplo #7")
	IssuesEPuntos           = idioma.Nuevo2[int, int]("%d of %d points", "%d de %d puntos")
	IssuesESinEstimar       = idioma.NuevoPlural("%s open without an estimate", "%s open without an estimate", "%s abierta sin estimar", "%s abiertas sin estimar")
	IssuesEEstimacion       = t("an estimate is a whole number from 0 to 999; in a project that estimates in sizes, XS, S, M, L, XL or XXL", "una estimación es un número entero de 0 a 999; en un proyecto que estima en tallas, XS, S, M, L, XL o XXL")
	IssuesESinEstimaciones  = t("this project does not use estimates: turn them on in Settings → General → Advanced → Sections", "este proyecto no usa estimaciones: se encienden en Ajustes → General → Avanzado → Secciones")
	IssuesEEscala           = t("the estimate scale is points, sizes or empty (off)", "la escala de estimación es points, sizes o vacía (apagada)")
)

// Plan de tareas.
var (
	IssuesEPlanNoVale       = t("the plan is not valid", "el plan no vale")
	IssuesEPlanDetalle      = idioma.Nuevo2[string, string]("%s: %s", "%s: %s")
	IssuesEPlanPadre        = idioma.Nuevo1[string]("the parent issue: %s", "el issue padre: %s")
	IssuesEPlanTarea        = idioma.Nuevo2[string, string]("task “%s”: %s", "la tarea «%s»: %s")
	IssuesEPlanTamano       = idioma.Nuevo1[int]("it takes 1 to %d tasks", "lleva entre 1 y %d tareas")
	IssuesEPlanSoloTareas   = t("when splitting an existing issue, only the tasks go in: its title, text and labels are not changed", "al repartir un issue que ya existe solo van las tareas: su título, texto y etiquetas no se tocan")
	IssuesEPlanID           = t("each task has an id of up to 40 letters, numbers, dots, hyphens or underscores", "cada tarea lleva un id de hasta 40 letras, números, punto, guion o guion bajo")
	IssuesEPlanIDRepetido   = idioma.Nuevo1[string]("the id “%s” is repeated", "el id «%s» está repetido")
	IssuesEPlanSinCola      = idioma.Nuevo1[string]("task “%s” sets a priority without entering the queue: remove priority or set queue: true (only if a person sends the plan: an agent does not fill the queue)", "la tarea «%s» dice prioridad sin entrar en la cola: quita priority o pon queue: true (solo si el plan lo manda una persona: un agente no llena la cola)")
	IssuesEPlanDependeFuera = idioma.Nuevo2[string, string]("task “%s” depends on “%s”, which is not in the plan", "la tarea «%s» depende de «%s», que no está en el plan")
	IssuesEPlanDependeSi    = idioma.Nuevo1[string]("task “%s” depends on itself", "la tarea «%s» depende de sí misma")
	IssuesEPlanCiclo        = idioma.Nuevo1[string]("there is a dependency cycle between %s", "hay un ciclo de dependencias entre %s")
	IssuesEPlanCerrado      = idioma.Nuevo1[int]("issue #%d is closed", "el issue #%d está cerrado")
)

// Cola de agentes.
var (
	IssuesEColaLlena          = t("the queue of this project is full", "la cola de este proyecto está llena")
	IssuesEColaCaben          = idioma.Nuevo2[string, int]("%s (it holds %d issues)", "%s (caben %d issues)")
	IssuesETope               = t("you cannot take more issues at once: deliver or release one", "no se pueden tomar más issues a la vez: entrega o suelta alguno")
	IssuesETomadasAgente      = idioma.Nuevo3[string, int64, int]("%s already has %d; its limit is %d", "%s ya tiene %d; su tope es %d")
	IssuesETomadasResponsable = idioma.Nuevo2[int64, int]("your agents already have %d in this project; the limit is %d", "tus agentes ya tienen %d en este proyecto; el tope es %d")
	IssuesETomadasProyecto    = idioma.Nuevo2[int64, int]("this project already has %d taken; the limit is %d", "este proyecto ya tiene %d tomados; el tope es %d")
	IssuesEEntreParentesis    = idioma.Nuevo2[string, string]("%s (%s)", "%s (%s)")
	IssuesENoEnCola           = t("that issue is not in the queue", "ese issue no está en la cola")
	IssuesENoLoTienes         = t("you do not have that issue taken: it expired, was released or someone else has it", "no tienes tomado ese issue: caducó, se soltó o lo tiene otro")
	IssuesEColaMotivo         = t("say in a few words why you release it or why it did not work out (up to 200 characters)", "di en pocas palabras por qué lo sueltas o por qué no salió (hasta 200 caracteres)")
	IssuesEPrioridad          = t("unknown priority: alta (high), normal or baja (low)", "prioridad desconocida: alta, normal o baja")
	IssuesECapacidad          = t("a skill is a word of up to 30 letters or numbers (+ # . _ - are allowed): up to 10 per issue and 30 per agent", "una capacidad es una palabra de hasta 30 letras o números (admite + # . _ -): hasta 10 por issue y 30 por agente")
	IssuesETopeDeclarado      = t("the limit you declare cannot exceed the project's per-agent limit", "el tope que declaras no puede pasar del tope por agente del proyecto")
	IssuesETopeTarea          = t("the limit is given in declared tokens (up to 10^15) and in minutes (up to 43200); 0 removes that limit", "el tope va en tokens declarados (hasta 10^15) y en minutos (hasta 43200); 0 quita ese tope")
	IssuesETalla              = t("unknown size: pequeña (small), mediana (medium) or grande (large)", "talla desconocida: pequeña, mediana o grande")
	IssuesENivel              = t("unknown level: bajo (low), medio (medium) or alto (high)", "nivel desconocido: bajo, medio o alto")
	IssuesECarpeta            = t("a folder is a path inside the project, such as docs or internal/web: up to 200 characters and without “..”", "una carpeta es una ruta dentro del proyecto, como docs o internal/web: hasta 200 caracteres y sin «..»")
	IssuesECarpetas           = t("too many folders: up to 10 per issue, 30 when asking and 20 in an agent's rules", "demasiadas carpetas: hasta 10 por issue, 30 al pedir y 20 en las reglas de un agente")
	IssuesEReglasEtiquetas    = t("rules take up to 20 labels, of up to 50 characters each", "en las reglas caben hasta 20 etiquetas, de hasta 50 caracteres cada una")
	IssuesEColaAjustes        = t("the lease is 1 to 168 hours; per agent, 1 to 30; per responsible, 1 to 150; taken in the project and in the queue, 1 to 500; attempts, 1 to 10", "el plazo va de 1 a 168 horas; por agente, de 1 a 30; por responsable, de 1 a 150; tomados en el proyecto y en la cola, de 1 a 500; intentos, de 1 a 10")
	IssuesEColaMover          = t("say which way: arriba (up), abajo (down) or primero (first)", "di hacia dónde: arriba, abajo o primero")
	IssuesEColaDevolver       = t("say which issues to put back, 1 to 100 numbers: there is no “all”", "di qué issues devolver, de 1 a 100 números: no hay «todos»")
	IssuesEPausaMotivo        = t("the pause reason takes up to 200 characters", "el motivo de la pausa cabe en 200 caracteres")
	IssuesEColaPersona        = t("the agent queue is filled by a person, not an agent", "la cola de agentes la llena una persona, no un agente")
	IssuesEColaCambio         = t("its text changed: read it and queue it again from its page", "cambió su texto: léelo y vuelve a ponerlo desde su ficha")
	IssuesEColaAgotado        = t("it used up its attempts: read them and put it back in the queue from its page", "agotó sus intentos: léelos y devuélvelo a la cola desde su ficha")
	IssuesESinIntento         = t("that attempt does not exist or what it said has already been deleted", "ese intento no existe o ya se borró lo que decía")
	IssuesECortacircuitos     = t("the circuit breaker takes 1 to 50 reverted changes in 1 to 168 hours; 0 changes turns it off", "el cortacircuitos va de 1 a 50 cambios revertidos en 1 a 168 horas; 0 cambios lo apaga")
	IssuesEEsperaCambio       = t("its text changed: a person who manages issues has to read it and queue it again, on its page or with “jh cola poner”", "cambió su texto: una persona que gestiona issues tiene que releerlo y volver a ponerlo, en su ficha o con «jh cola poner»")
	IssuesEEsperaIntentos     = idioma.NuevoPlural("%s unsuccessful attempt: waiting for a person", "%s unsuccessful attempts: waiting for a person", "%s intentos sin éxito: espera a una persona", "%s intentos sin éxito: espera a una persona")
	IssuesEEsperaPruebas      = t("delivered, waiting for the tests", "entregado, esperando las pruebas")
	IssuesEEsperaTope         = t("it went over its limit: waiting for a person to raise it or queue it again", "pasó su tope: espera a que una persona lo suba o vuelva a ponerlo")
	IssuesEEsperaBloqueo      = t("blocked by another open issue", "bloqueado por otro issue abierto")
	IssuesEEsperaPregunta     = t("waiting for a person to answer a question", "espera que una persona conteste una pregunta")
	IssuesEEsperaAsignado     = idioma.Nuevo1[string]("assigned to %s", "asignado a %s")
	IssuesEEsperaReparto      = t("split up: waiting for its open sub-issues", "repartido: esperan sus sub-issues abiertos")
	IssuesEEsperaPausa        = t("handing out is paused: a person resumes it", "reparto pausado: lo reanuda una persona")
	IssuesEEsperaPlan         = idioma.Nuevo1[int]("plan #%d is paused: a person resumes it", "plan #%d en pausa: lo reanuda una persona")
	IssuesEEsperaChoque       = idioma.Nuevo1[string]("waiting because of a clash: %s", "espera por choque: %s")
	IssuesENadiePidio         = t("no agent has asked for a task in 24 hours", "ningún agente ha pedido tarea en 24 horas")
	IssuesENadiePuede         = t("none of the agents that asked in the last 24 hours can take it", "ninguno de los agentes que han pedido en 24 horas puede tomarlo")
	IssuesEOtroAgente         = t("another agent", "otro agente")
	IssuesEChoqueSinEntrar    = idioma.Nuevo2[string, string]("%s has unlanded changes in %s", "%s lleva cambios sin entrar en %s")
	IssuesEChoqueTiene        = idioma.Nuevo3[string, int, string]("%s has #%d in %s", "%s tiene #%d en %s")
	IssuesEChoqueAviso        = idioma.Nuevo2[string, string]("%s said it is going to touch %s", "%s avisó que va a tocar %s")
	IssuesEHizo               = t("Did", "Hizo")
	IssuesEIntento            = t("Tried", "Intentó")
	IssuesEPorQueLoDejo       = t("Why it was handed over", "Por qué lo dejó")
	IssuesEPorQueNoSalio      = t("Why it did not work out", "Por qué no salió")
	IssuesERelevo             = t("handed it over", "lo dejó de relevo")
	IssuesESolto              = t("released it", "lo soltó")
	IssuesERetirado           = t("a person took it away", "se lo retiró una persona")
	IssuesECaduco             = t("expired", "caducó")
	IssuesERevertido          = t("its change was reverted", "su cambio se revirtió")
	IssuesETopeTokens         = idioma.Nuevo2[int64, int64]("declared tokens %d of %d", "tokens declarados %d de %d")
	IssuesETopeMinutos        = idioma.Nuevo2[int, int]("%d of %d minutes", "%d de %d minutos")
	IssuesERevertidoUno       = idioma.Nuevo3[int, int, string]("%d reverted change in %d h (%s)", "%d cambio revertido en %d h (%s)")
	IssuesERevertidos         = idioma.Nuevo3[int, int, string]("%d reverted changes in %d h (%s)", "%d cambios revertidos en %d h (%s)")
	IssuesEReglaEtiquetas     = idioma.Nuevo1[string]("with any of these labels: %s", "con alguna de estas etiquetas: %s")
	IssuesEReglaCarpetas      = idioma.Nuevo1[string]("only in these folders: %s", "solo de estas carpetas: %s")
	IssuesEReglaY             = t("; and ", "; y ")
	IssuesEPrioridadAlta      = t("high", "alta")
	IssuesEPrioridadNormal    = t("normal", "normal")
	IssuesEPrioridadBaja      = t("low", "baja")
	IssuesETallaPequena       = t("small", "pequeña")
	IssuesETallaMediana       = t("medium", "mediana")
	IssuesETallaGrande        = t("large", "grande")
	IssuesENivelBajo          = t("low", "bajo")
	IssuesENivelMedio         = t("medium", "medio")
	IssuesENivelAlto          = t("high", "alto")
	IssuesENoLeTocaSolto      = t("they already released it and it is not given to them again", "ya la soltaron y no se les vuelve a dar")
	IssuesENoLeTocaSaber      = t("asks for a skill not declared when asking", "pide saber algo no declarado al pedir")
	IssuesENoLeTocaCarpetas   = t("touches folders not declared when asking", "toca carpetas no declaradas al pedir")
	IssuesENoLeTocaTalla      = t("its size is bigger than the declared one", "su talla es mayor que la declarada")
	IssuesENoLeTocaNivel      = t("the level it asks for is higher than the declared one", "el nivel que pide es mayor que el declarado")
	IssuesENoLeTocaReglas     = t("falls outside the rules a person set for them", "queda fuera de las reglas que una persona les puso")
	IssuesENoLeTocaChoque     = t("another agent is in its folders", "hay otro agente en sus carpetas")
)

// Preguntas, recados y notas del enjambre.
var (
	IssuesEPreguntaNoExiste = t("that question does not exist", "no existe esa pregunta")
	IssuesEPreguntaCerrada  = t("that question is no longer waiting for an answer", "esa pregunta ya no espera respuesta")
	IssuesEQuienResponde    = t("whoever is responsible for the agent or manages issues answers, and always a person", "responde quien responde por el agente o quien gestiona issues, y siempre una persona")
	IssuesERespuesta        = t("choose an option or write the answer: up to 2000 characters", "elige una opción o escribe la respuesta: hasta 2000 caracteres")
	IssuesEPreguntaAjustes  = t("the deadline is 1 to 720 hours; per agent, 1 to 50; per responsible and in the project, 1 to 150; in 24 hours, 1 to 1000", "el plazo va de 1 a 720 horas; por agente, de 1 a 50; por responsable y en el proyecto, de 1 a 150; en 24 horas, de 1 a 1000")

	IssuesERecadoTexto   = t("write the errand: up to 500 characters", "escribe el recado: hasta 500 caracteres")
	IssuesERecadoHoras   = t("an errand lasts 1 to 168 hours", "un recado dura de 1 a 168 horas")
	IssuesERecadoAQuien  = t("say who it is for: the name the agent works under, or the number of the issue it has taken (one of the two)", "di a quién: el nombre con que trabaja el agente, o el número del issue que tiene tomado (una de las dos cosas)")
	IssuesERecadoNadie   = t("nobody has that issue taken right now", "nadie tiene tomado ese issue ahora")
	IssuesERecadoVarios  = t("several people work under that name: send it to the issue it has taken", "varias personas trabajan con ese nombre: mándalo al issue que tiene tomado")
	IssuesERecadoQuien   = t("only whoever is responsible for that agent or manages the project, being a member of it, can send it an errand", "solo puede mandarle un recado quien responde por ese agente o quien gestiona el proyecto, siendo miembro de él")
	IssuesERecadoPersona = t("an errand is sent by a person: an agent does not send errands, to another or to itself", "un recado lo manda una persona: un agente no manda recados, ni a otro ni a sí mismo")
	IssuesERecadoTope    = idioma.Nuevo3[int, int, int]("there are too many unread errands (%d per agent, %d per person and %d in the project fit): wait until they are read or delete one", "hay demasiados recados sin leer (caben %d por agente, %d por persona y %d en el proyecto): espera a que los lea o borra alguno")
	IssuesERecadoNo      = t("that errand does not exist", "no existe ese recado")

	IssuesENotaTexto    = t("write the note: one or two sentences, up to 400 characters", "escribe la nota: una o dos frases, hasta 400 caracteres")
	IssuesENotaRuta     = t("the path is that of a file or folder of the project: relative, without “..” and up to 300 characters", "la ruta es la de un archivo o carpeta del proyecto: relativa, sin «..» y de hasta 300 caracteres")
	IssuesENotaDias     = t("a note lasts 1 to 180 days", "una nota dura de 1 a 180 días")
	IssuesENotaMotivo   = t("the reason goes on one line of up to 200 characters", "el motivo va en una línea de hasta 200 caracteres")
	IssuesENotaTope     = idioma.Nuevo2[int, int]("there are too many current notes (%d fit in the project and %d per responsible): delete or retire the ones that are no longer useful", "hay demasiadas notas vigentes (caben %d en el proyecto y %d por responsable): borra o retira las que ya no sirvan")
	IssuesENotaNoExiste = t("that note does not exist", "no existe esa nota")
	IssuesENotaAjena    = t("an agent only deletes or retires its own notes, and not those a person pinned", "un agente solo borra o retira sus notas, y no las que una persona fijó")
	IssuesENotaRetirada = t("that note was already retired", "esa nota ya estaba retirada")
)

// Filtros guardados, búsquedas y tipos de issue.
var (
	IssuesEFiltroNoExiste   = t("that filter does not exist", "ese filtro no existe")
	IssuesEFiltroNombre     = t("the filter name must be 1 to 60 characters long", "el nombre del filtro debe tener entre 1 y 60 caracteres")
	IssuesEFiltroBusqueda   = t("the filter search must be 1 to 500 characters long", "la búsqueda del filtro debe tener entre 1 y 500 caracteres")
	IssuesEFiltroValores    = t("too many values: at most 20 per qualifier", "son demasiados valores: como mucho 20 en cada calificador")
	IssuesEFiltroRepetido   = t("there is already a filter with that name", "ya hay un filtro con ese nombre")
	IssuesEFiltroTope       = t("you reached the maximum of 20 filters in this list: delete one to save another", "llegaste al máximo de 20 filtros en esta lista: borra alguno para guardar otro")
	IssuesEFiltroTriaje     = t("shared filters are changed by whoever can triage issues (Contributor role or higher)", "los filtros compartidos los cambia quien puede clasificar issues (rol Contribuidor o superior)")
	IssuesEFiltroAvisos     = t("you already have 10 filters with notifications in this project: turn one off", "ya tienes 10 filtros con aviso en este proyecto: apaga alguno")
	IssuesEFiltroAncho      = t("that filter has more than 500 issues: narrow it to turn on notifications", "ese filtro tiene más de 500 issues: estréchalo para activar el aviso")
	IssuesEBusquedaNoExiste = t("that saved search does not exist", "esa búsqueda guardada no existe")
	IssuesEBusquedaRepetida = t("you already have a saved search with that name", "ya tienes una búsqueda guardada con ese nombre")
	IssuesEBusquedaTope     = t("you reached the maximum of 20 saved searches: delete one to save another", "llegaste al máximo de 20 búsquedas guardadas: borra alguna para guardar otra")
	IssuesEBusquedaClase    = t("the kind is issues, discusiones (discussions) or proyectos (projects)", "la clase es issues, discusiones o proyectos")

	IssuesETipoNombre    = t("the type name must be 1 to 30 characters long, without quotes, commas, colons or line breaks", "el nombre del tipo debe tener entre 1 y 30 caracteres, sin comillas, comas, dos puntos ni saltos de línea")
	IssuesETipoReservado = t("that name already means something else in searches: issue, pregunta, idea, ninguno and none are not allowed", "ese nombre ya significa otra cosa en las búsquedas: issue, pregunta, idea, ninguno y none no valen")
	IssuesETipoColor     = t("the color must be a six-digit hexadecimal value", "el color debe ser un valor hexadecimal de seis cifras")
	IssuesETipoRepetido  = t("there is already a type with that name", "ya hay un tipo con ese nombre")
	IssuesETipoTope      = t("an organization allows up to 10 issue types", "una organización admite hasta 10 tipos de issue")
	IssuesETipoNoExiste  = t("that issue type does not exist in the project's organization", "ese tipo de issue no existe en la organización del proyecto")
	IssuesEColorTeja     = t("Brick", "Teja")
	IssuesEColorOcre     = t("Ochre", "Ocre")
	IssuesEColorVerde    = t("Green", "Verde")
	IssuesEColorPetroleo = t("Teal", "Petróleo")
	IssuesEColorAzul     = t("Blue", "Azul")
	IssuesEColorCiruela  = t("Plum", "Ciruela")
	IssuesEColorGris     = t("Gray", "Gris")
)

// Relaciones, transferencias, autoría y conversión.
var (
	IssuesERelMismo      = t("an issue cannot be related to itself", "un issue no puede relacionarse consigo mismo")
	IssuesERelCicloPadre = t("that would create a cycle: that issue already hangs from this one", "eso crearía un ciclo: ese issue ya cuelga de este")
	IssuesERelNiveles    = t("sub-issues go up to 8 levels", "los sub-issues llegan hasta 8 niveles")
	IssuesERelCicloDep   = t("that would create a dependency cycle: that issue already depends on this one", "eso crearía un ciclo de dependencias: ese issue ya depende de este")
	IssuesERelNoExiste   = t("that issue does not exist in this project", "ese issue no existe en este proyecto")

	IssuesECruzClase     = t("the relation with another project is blocked_by, blocks, parent or sub_issue", "la relación con otro proyecto es blocked_by, blocks, parent o sub_issue")
	IssuesECruzMismo     = t("that issue is in this project: use the usual relations", "ese issue es de este proyecto: usa las relaciones de siempre")
	IssuesECruzOrg       = t("only issues of the same organization can be related; one from another organization gets mentioned", "solo se relacionan issues de la misma organización; a otra se la cita")
	IssuesECruzArchivado = t("an archived project does not accept new relations", "un proyecto archivado no admite relaciones nuevas")
	IssuesECruzTope      = t("an issue allows up to 50 relations with other projects", "un issue admite hasta 50 relaciones con otros proyectos")
	IssuesECruzNoExiste  = t("that issue does not exist in that project, or you have no access", "no existe ese issue en ese proyecto, o no tienes acceso")

	IssuesETransferMismo    = t("choose another project: the issue is already in that one", "elige otro proyecto: el issue ya está en ese")
	IssuesETransferProyecto = t("that project does not exist in the organization or is archived", "ese proyecto no existe en la organización o está archivado")
	IssuesETransferido      = t("that issue was already transferred to another project", "ese issue ya se transfirió a otro proyecto")
	IssuesETransferCambio   = t("the issue changed while it was being transferred: try again", "el issue cambió mientras se transfería: inténtalo otra vez")
	IssuesETransferApagados = idioma.Nuevo1[string]("%s: that project has issues turned off", "%s: ese proyecto tiene los issues apagados")

	IssuesEAutorSolo      = t("only whoever opened the issue or maintains the project can change it", "solo quien abrió el issue o quien mantiene el proyecto puede cambiarlo")
	IssuesEAutorEditar    = t("the issue is locked: you can delete your comments, but not edit them", "el issue está bloqueado: puedes borrar tus comentarios, pero no editarlos")
	IssuesEAutorBloqueado = t("the issue is locked: only a project maintainer can reopen it or change its title and description", "el issue está bloqueado: solo quien mantiene el proyecto puede reabrirlo o cambiar su título y descripción")
	IssuesEAutorCerrado   = t("someone else closed the issue: only a project maintainer can reopen it or change its title and description", "el issue lo cerró otra persona: solo quien mantiene el proyecto puede reabrirlo o cambiar su título y descripción")
	IssuesEAutorMotivo    = t("to reopen an issue that a change closed, write in a comment what is still failing", "para reabrir un issue que cerró un cambio, escribe en un comentario qué sigue fallando")
	IssuesEAutorMovido    = t("the issue was transferred to another project: here only a project maintainer changes it", "el issue se transfirió a otro proyecto: aquí solo lo cambia quien mantiene el proyecto")

	IssuesEConvertido   = t("this issue was turned into a discussion: the work continues there", "este issue se convirtió en una discusión: el trabajo sigue allí")
	IssuesEDeDiscusion  = t("this issue came out of a discussion: it is not converted back", "este issue salió de una discusión: no se convierte de vuelta")
	IssuesENoConvertido = t("this issue is not turned into a discussion", "este issue no está convertido en una discusión")
)

// Cuánto costó un issue.
var (
	IssuesECosteSoloCambios = t("Only the spend declared with the @N of one of its changes is added up: what was sent without @N, or with another, cannot be attributed to this issue.", "Solo suma el gasto declarado con el @N de un cambio suyo: lo enviado sin @N, o con otro, no se puede atribuir a este issue.")
	IssuesECosteNoConsta    = t("A change that does not say it in its reason or its task is not recorded.", "Un cambio que no lo dice en su motivo ni en su tarea no consta.")
	IssuesECosteSinGasto    = idioma.NuevoPlural("One change has no declared spend.", "%s changes have no declared spend.", "Un cambio no tiene gasto declarado.", "%s cambios no tienen gasto declarado.")
	IssuesECosteCompartido  = idioma.NuevoPlural("One change also belongs to another issue: its tokens count in full in both.", "%s changes also belong to other issues: their tokens count in full in each one.", "Un cambio es también de otro issue: sus tokens cuentan enteros en los dos.", "%s cambios son también de otros issues: sus tokens cuentan enteros en cada uno.")
	IssuesECosteFuera       = idioma.NuevoPlural("One change belongs to another project: its spend is not added.", "%s changes belong to another project: their spend is not added.", "Un cambio es de otro proyecto: su gasto no se suma.", "%s cambios son de otro proyecto: su gasto no se suma.")
	IssuesECosteNombra      = idioma.NuevoPlural("One change only mentions it: it does not count.", "%s changes only mention it: they do not count.", "Un cambio solo lo nombra: no cuenta.", "%s cambios solo lo nombran: no cuentan.")
	IssuesECosteSubFuera    = idioma.NuevoPlural("One sub-issue belongs to another project and is not added.", "%s sub-issues belong to other projects and are not added.", "Un sub-issue es de otro proyecto y no se suma.", "%s sub-issues son de otros proyectos y no se suman.")
	IssuesECosteToma        = t("A take cut short by removing the assignment or taking the issue out of the queue is not recorded.", "Una toma que se corta quitando la asignación o sacando el issue de la cola no queda anotada.")
	IssuesECosteSinCola     = t("It is not recorded when it was queued: this is known for what is still in the queue and for what someone had taken when it was closed.", "No consta cuándo se puso en la cola: se sabe de lo que sigue en ella y de lo que alguien tenía tomado al cerrarse.")
	IssuesECosteRecortado   = t("There is more than is read at once: the figures fall short.", "Hay más de lo que se lee de una vez: las cuentas se quedan cortas.")
)

// Plantillas de issue y sus formularios.
var (
	IssuesEEnBlanco      = t("Blank issue", "Issue en blanco")
	IssuesESinPlantilla  = t("No template.", "Sin plantilla.")
	IssuesETopeArchivos  = idioma.Nuevo2[int, int]("at most %d files and %d KiB are read, by name: the rest are not offered", "se leen como mucho %d archivos y %d KiB, por nombre: el resto no se ofrece")
	IssuesETopeDesde     = idioma.Nuevo2[int, int]("at most %d files and %d KiB are read, by name: from this one on none is offered", "se leen como mucho %d archivos y %d KiB, por nombre: desde este no se ofrece ninguno")
	IssuesENombreUsado   = idioma.Nuevo2[string, string]("the name “%s” is already used by %s; rename the file", "el nombre «%s» ya lo usa %s; cámbiale el nombre al archivo")
	IssuesEEnlaceFaltan  = idioma.Nuevo1[int]("link %d in `contact_links`: `name` or `url` is missing", "enlace %d de `contact_links`: faltan `name` o `url`")
	IssuesEEnlaceURL     = idioma.Nuevo1[string]("link “%s”: `url` must be a complete http or https address", "enlace «%s»: `url` debe ser una dirección http o https completa")
	IssuesEExtension     = t("only .md, .yml and .yaml files are read: change its extension or move it out of the folder", "solo se leen archivos .md, .yml y .yaml: cámbiale la extensión o sácalo de la carpeta")
	IssuesENoSeLeyo      = idioma.Nuevo1[int]("it could not be read: it has to be text of at most %d KiB", "no se pudo leer: tiene que ser texto de %d KiB como mucho")
	IssuesEArchivoGrande = t("the file is over 64 KiB: it is not used", "el archivo pesa más de 64 KiB: no se usa")

	IssuesEFormOpcion         = t("each option is a text, or `label` with `required`", "cada opción es un texto, o `label` con `required`")
	IssuesEFormOpcionBool     = t("in an option, `required` is true or false", "en una opción, `required` es true o false")
	IssuesEFormNoAnaliza      = t("the file could not be parsed", "no se pudo analizar el archivo")
	IssuesEFormVacio          = t("the file is empty", "el archivo está vacío")
	IssuesEFormSinNombre      = t("`name` is missing, the name shown when choosing the template", "falta `name`, el nombre que se ve al elegir la plantilla")
	IssuesEFormKind           = idioma.Nuevo1[string]("`kind` is “%s”; it must be issue, pregunta or idea", "`kind` es «%s»; debe ser issue, pregunta o idea")
	IssuesEFormSinBody        = t("`body` is missing: the list of form fields", "falta `body`: la lista de campos del formulario")
	IssuesEFormMuchosCampos   = idioma.Nuevo2[int, int]("`body` has %d fields; the maximum is %d", "`body` tiene %d campos; el máximo es %d")
	IssuesEFormCampoN         = idioma.Nuevo1[int]("field %d of `body`", "campo %d de `body`")
	IssuesEFormCampo          = idioma.Nuevo1[string]("field “%s”", "campo «%s»")
	IssuesEFormSinType        = idioma.Nuevo2[string, string]("%s: `type` is missing (%s)", "%s: falta `type` (%s)")
	IssuesEFormType           = idioma.Nuevo3[string, string, string]("%s: `type` “%s” does not exist; use %s", "%s: `type` «%s» no existe; usa %s")
	IssuesEFormSinValue       = idioma.Nuevo1[string]("%s (markdown): `value` is missing, the text to show", "%s (markdown): falta `value`, el texto que se muestra")
	IssuesEFormRequiredTexto  = idioma.Nuevo1[string]("%s (markdown): `required` makes no sense in an informational text", "%s (markdown): `required` no tiene sentido en un texto informativo")
	IssuesEFormSinLabel       = idioma.Nuevo2[string, string]("%s (%s): `label` is missing", "%s (%s): falta `label`")
	IssuesEFormSinID          = idioma.Nuevo1[string]("%s: `id` is missing (letters, numbers, - and _)", "%s: falta `id` (letras, números, - y _)")
	IssuesEFormID             = idioma.Nuevo2[string, string]("%s: `id` “%s” is not valid; use only letters, numbers, - and _ (up to 40)", "%s: `id` «%s» no vale; usa solo letras, números, - y _ (hasta 40)")
	IssuesEFormIDRepetido     = idioma.Nuevo2[string, string]("%s: the `id` “%s” is repeated", "%s: el `id` «%s» está repetido")
	IssuesEFormRequiredOpcion = idioma.Nuevo1[string]("%s: `required` in an option only works in checkboxes", "%s: `required` en una opción solo vale en checkboxes")
	IssuesEFormSinOptions     = idioma.Nuevo1[string]("%s: `options` are missing", "%s: faltan `options`")
	IssuesEFormOpcionesVacias = idioma.Nuevo1[string]("%s: there are empty or repeated options in `options`", "%s: hay opciones vacías o repetidas en `options`")
	IssuesEFormMuchasOpciones = idioma.Nuevo3[string, int, int]("%s: there are %d options; the maximum is %d", "%s: hay %d opciones; el máximo es %d")
	IssuesEFormPlaceholder    = idioma.Nuevo2[string, string]("%s: `placeholder` is not used in %s", "%s: `placeholder` no se usa en %s")
	IssuesEFormOptions        = idioma.Nuevo1[string]("%s: `options` only works in dropdown and checkboxes", "%s: `options` solo vale en dropdown y checkboxes")
	IssuesEFormMultiple       = idioma.Nuevo1[string]("%s: `multiple` only works in dropdown (checkboxes already allow several)", "%s: `multiple` solo vale en dropdown (las casillas ya admiten varias)")
	IssuesEFormSinRespuestas  = t("`body` needs at least one field that can be answered, besides the markdown text", "`body` necesita al menos un campo que se pueda responder, además del texto markdown")
	IssuesEFormValueOpcion    = t("`value` has to be one of its `options`", "`value` tiene que ser una de sus `options`")
	IssuesEFormValueCasillas  = t("`value` is not used in checkboxes", "`value` no se usa en checkboxes")
	IssuesEFormValueLargo     = idioma.Nuevo1[int]("`value` is over %d characters", "`value` pasa de %d caracteres")
	IssuesEFormEn             = idioma.Nuevo2[string, string]("%s: %s", "%s: %s")

	IssuesEYAMLLinea       = idioma.Nuevo2[string, string]("line %s: %s", "línea %s: %s")
	IssuesEYAMLNoVale      = t("it is not valid YAML", "no es un YAML válido")
	IssuesEYAMLDesconocido = idioma.Nuevo1[string]("“%s” is not a field I know (check how it is spelled)", "«%s» no es un campo que conozca (revisa cómo está escrito)")
	IssuesEYAMLBool        = t("true or false", "verdadero o falso (true o false)")
	IssuesEYAMLTexto       = t("a text", "un texto")
	IssuesEYAMLNumero      = t("a number", "un número")
	IssuesEYAMLLista       = t("a list", "una lista")
	IssuesEYAMLCampos      = t("a list of fields", "una lista de campos")
	IssuesEYAMLBloque      = t("a block of fields", "un bloque de campos")
	IssuesEYAMLHayLista    = idioma.Nuevo1[string]("there is a list here and %s was expected", "aquí hay una lista y se esperaba %s")
	IssuesEYAMLHayBloque   = idioma.Nuevo1[string]("there is a block here and %s was expected", "aquí hay un bloque y se esperaba %s")
	IssuesEYAMLValor       = idioma.Nuevo2[string, string]("“%s” is not valid here; %s was expected", "«%s» no vale aquí; se esperaba %s")
	IssuesEYAMLTabulador   = t("there is a character YAML does not allow; if it is a tab, indent with spaces", "hay un carácter que YAML no admite; si es un tabulador, sangra con espacios")
	IssuesEYAMLSangria     = t("the indentation does not add up (each level has two more spaces) or a `:` is missing", "la sangría no cuadra (cada nivel lleva dos espacios más) o falta un `:`")
	IssuesEYAMLDosPuntos   = t("there is a `:` where it does not belong; if it is part of a text, put it in quotes", "hay un `:` donde no toca; si es parte de un texto, ponlo entre comillas")
	IssuesEYAMLGuion       = t("a `-` is missing at the start of a list item", "falta un `-` al empezar un elemento de la lista")
	IssuesEYAMLCierre      = t("a bracket or a quote is not closed", "falta cerrar un corchete o una comilla")

	IssuesERespLargas       = t("The answers are too long together. Shorten them or move them to a comment.", "Las respuestas juntas son demasiado largas. Acórtalas o pásalas a un comentario.")
	IssuesERespMaximo       = idioma.Nuevo1[int]("Maximum %d characters.", "Máximo %d caracteres.")
	IssuesERespDeLaLista    = t("Choose one of the options in the list.", "Elige una de las opciones de la lista.")
	IssuesERespSoloUna      = t("Choose only one option.", "Elige solo una opción.")
	IssuesERespSoloCasillas = t("Check only the boxes the form offers.", "Marca solo las casillas que ofrece el formulario.")
	IssuesERespMarca        = t("Check the box to continue.", "Marca la casilla para continuar.")
	IssuesERespMarcaUna     = t("Check at least one box.", "Marca al menos una casilla.")
	IssuesERespFalta        = idioma.Nuevo1[string]("Still to check: %s.", "Falta marcar %s.")
	IssuesERespYMas         = idioma.Nuevo2[string, int]("%s and %d more", "%s y %d más")
	IssuesERespComillas     = idioma.Nuevo1[string]("“%s”", "«%s»")
	IssuesERespVacia        = t("_No response_", "_Sin respuesta_")
	IssuesERespObligatorio  = t("This field is required.", "Este campo es obligatorio.")
)

// Filtro de contenido: lo que no entra al tronco (internal/filtro).
var (
	IssuesEProyectosTope  = t("The installation reached the maximum number of projects it allows: right now none can be created, imported or forked. It is not because of your account. Tell whoever administers it.", "La instalación llegó al máximo de proyectos que admite: ahora no se puede crear, importar ni derivar ninguno. No es por tu cuenta. Avisa a quien la administra.")
	IssuesEArchivoPesa    = idioma.Nuevo2[string, string]("takes %s and the per-file maximum is %s", "ocupa %s y el máximo por archivo es %s")
	IssuesESinEspacio     = t("It did not land: there is no space left for this change. Code, history and the copy for git clone only go down by deleting the project; you can still read, clone and delete. To make room, delete attachments or the copy of your closed or merged proposals (Settings → Your work → Storage). If you delete a project, the copy kept of it keeps counting until it expires; removing files from the code does not free anything, and nothing is deleted on its own.", "No entró: no queda espacio para este cambio. El código, el historial y la copia para git clone solo bajan al borrar el proyecto; se puede seguir leyendo, clonando y borrando. Para hacer sitio borra adjuntos o la copia de tus propuestas cerradas o unidas (Ajustes → Tu trabajo → Espacio). Si borras un proyecto, la copia que se guarda de él sigue contando hasta que caduca; quitar archivos del código no libera, y nada se borra solo.")
	IssuesEArreglo        = idioma.Nuevo3[string, string, string]("%s %s. Fix: %s.", "%s %s. Arreglo: %s.")
	IssuesEYArchivosMas   = idioma.Nuevo1[int]("And %d more.", "Y %d más.")
	IssuesESoloCodigo     = idioma.Nuevo1[string]("It did not land: only source code is versioned. %s", "No entró: solo se versiona código fuente. %s")
	IssuesEIgnorados      = idioma.Nuevo1[string]("It did not land: it brings files that .gitignore or .jigignore ignore; remove them from what you send or change that rule. %s", "No entró: trae archivos que .gitignore o .jigignore ignoran; quítalos del envío o cambia esa regla. %s")
	IssuesECambioGrande   = idioma.Nuevo2[string, string]("It did not land: the change brings %s of new content and the maximum per change is %s. Split it or take out what is not code.", "No entró: el cambio trae %s de contenido nuevo y el máximo por cambio es %s. Divídelo o saca lo que no sea código.")
	IssuesEEnElTexto      = idioma.Nuevo2[string, string]("%s in the text “%s”", "%s en el texto «%s»")
	IssuesEComaLinea      = idioma.Nuevo2[string, int]("%s, line %d", "%s, línea %d")
	IssuesEEnLaLinea      = idioma.Nuevo2[string, int]("%s on line %d", "%s en la línea %d")
	IssuesEScanMas        = idioma.Nuevo1[int]("and %d more", "y %d más")
	IssuesEScanFrena      = t("It did not land: the [scan] rules in jig.toml stop it", "No entró: lo frenan las reglas [scan] de jig.toml")
	IssuesEScanDeclara    = idioma.Nuevo1[string]("%s. Remove it or, if it is a false alarm, declare [[scan.allow]].", "%s. Quítalo o, si es una falsa alarma, declara [[scan.allow]].")
	IssuesEScanDelTexto   = idioma.Nuevo1[string]("%s. Remove it from the text and try again.", "%s. Quítalo del texto y repite.")
	IssuesEScanRepite     = idioma.Nuevo1[string]("%s. Remove it and try again.", "%s. Quítalo y repite.")
	IssuesEClaseClave     = t("key", "clave")
	IssuesEClaseCorreo    = t("email", "correo")
	IssuesEClaseIP        = t("IP address", "dirección IP")
	IssuesEClaseCuenta    = t("path of an account on the machine", "ruta de una cuenta de la máquina")
	IssuesEClasePersona   = t("person's name", "nombre de persona")
	IssuesEClasePrivada   = t("private word", "palabra privada")
	IssuesEClaseRuta      = t("path that does not go in", "ruta que no entra")
	IssuesEClaseDato      = t("data", "dato")
	IssuesETextoCampo     = idioma.Nuevo1[string]("Text “%s”", "Texto «%s»")
	IssuesEClavePublica   = idioma.Nuevo2[string, string]("%s: %s in a public project; anyone can see it. Change the keys; to stop this warning: [scan] public_warning_off", "%s: %s en un proyecto público; cualquiera puede verlo. Cambia las claves; para no avisar: [scan] public_warning_off")
	IssuesEScanWarn       = t("flagged by a [scan] rule set to warn", "lo marcó una regla [scan] en warn")
	IssuesEScanWarnClase  = idioma.Nuevo1[string]("%s, [scan] rule set to warn", "%s, regla [scan] en warn")
	IssuesEQuitaloDeclara = t("Remove it or declare [[scan.allow]]", "Quítalo o declara [[scan.allow]]")
	IssuesEQuitala        = t("Remove it", "Quítala")
	IssuesENoEscribas     = t("Do not write that data in the change's texts", "No escribas ese dato en los textos del cambio")
	IssuesEPorExcepcion   = idioma.Nuevo1[string]("%s. It landed through the [land] allow exception", "%s. Entró por la excepción de [land] allow")
	IssuesENoVersionar    = idioma.Nuevo1[string]("%s. If it should not be versioned, add it to .jigignore and delete it", "%s. Si no debe versionarse, añádelo a .jigignore y bórralo")
	IssuesEPareceGenerado = idioma.Nuevo1[string]("%s looks like generated content", "%s parece contenido generado")
	IssuesENoEsCodigo     = idioma.Nuevo1[string]("%s is not source code", "%s no es código fuente")
)
