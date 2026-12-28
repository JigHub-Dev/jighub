package textos

// Un aviso se guarda ya escrito, casi siempre en español y a veces en el idioma por omisión, y cada quien lo lee en el suyo:
// AvisoGuardado reconoce la frase por su forma y la vuelve a escribir. Lo que no reconoce (un título de issue, el motivo de un
// cambio, lo que escribió una persona) sale como está. Las formas van por clase de aviso, para no traducir texto ajeno.

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"jighub/internal/idioma"
)

// avisoFrase es un texto de este paquete, con o sin datos.
type avisoFrase interface{ En(idioma.Lengua) string }

// avisoFijo es una frase que solo se guarda en español: en inglés no se reconoce, para no confundirla con texto ajeno.
type avisoFijo struct{ idioma.Texto }

func avisoES(en, es string) avisoFrase { return avisoFijo{plantilla(en, es)} }

// avisoUnido es un aviso armado con varios textos seguidos.
type avisoUnido struct {
	sep    []string // lo que va entre cada dos
	partes []avisoFrase
}

func (u avisoUnido) En(l idioma.Lengua) string {
	out := u.partes[0].En(l)
	for i, p := range u.partes[1:] {
		out += u.sep[i] + p.En(l)
	}
	return out
}

var avisoMarca = regexp.MustCompile(`%(?:\[(\d+)\])?([sd%])`)

// avisoLeida es una forma en el idioma en que pudo guardarse.
type avisoLeida struct {
	frase          avisoFrase
	entera, inicio *regexp.Regexp // inicio: para varias frases seguidas
	datos          []int          // qué dato es cada grupo
	citado         []bool         // va entre comillas: es de quien lo escribió y no se toca
}

func avisoLeer(f avisoFrase, l idioma.Lengua) avisoLeida {
	format := f.En(l)
	var b strings.Builder
	var datos []int
	var quoted []bool
	last, next := 0, 0
	for _, m := range avisoMarca.FindAllStringSubmatchIndex(format, -1) {
		b.WriteString(regexp.QuoteMeta(format[last:m[0]]))
		last = m[1]
		verb := format[m[4]:m[5]]
		if verb == "%" {
			b.WriteString("%")
			continue
		}
		if m[2] >= 0 {
			next, _ = strconv.Atoi(format[m[2]:m[3]])
			next--
		}
		datos = append(datos, next)
		quoted = append(quoted, strings.HasSuffix(format[:m[0]], "«") || strings.HasSuffix(format[:m[0]], "“"))
		next++
		if verb == "d" {
			b.WriteString(`(\d+)`)
		} else {
			b.WriteString(`(.+?)`)
		}
	}
	tail := format[last:]
	b.WriteString(regexp.QuoteMeta(tail))
	body := b.String()
	out := avisoLeida{frase: f, datos: datos, citado: quoted, entera: regexp.MustCompile(`(?s)^` + body + `$`)}
	if strings.HasSuffix(tail, ".") || strings.HasSuffix(tail, ")") {
		out.inicio = regexp.MustCompile(`(?s)^` + body + `(?:([ \n]+)|$)`)
	} else {
		out.inicio = regexp.MustCompile(`(?s)^` + body + `()$`)
	}
	return out
}

func (f avisoLeida) escribir(formas []avisoLeida, l idioma.Lengua, m []string, depth int) string {
	args := map[int]string{}
	for i, at := range f.datos {
		if args[at] = m[i+1]; !f.citado[i] {
			args[at] = avisoDato(formas, l, m[i+1], depth+1)
		}
	}
	format := f.frase.En(l)
	next := 0
	return avisoMarca.ReplaceAllStringFunc(format, func(marca string) string {
		sub := avisoMarca.FindStringSubmatch(marca)
		if sub[2] == "%" {
			return "%"
		}
		if sub[1] != "" {
			next, _ = strconv.Atoi(sub[1])
			next--
		}
		v := args[next]
		next++
		return v
	})
}

var (
	avisoFechaES    = regexp.MustCompile(`^(\d{1,2}) (ene|feb|mar|abr|may|jun|jul|ago|sep|oct|nov|dic) (\d{4})(, \d\d:\d\d)?( a las (\d\d:\d\d) UTC)?$`)
	avisoDuracionES = regexp.MustCompile(`^(\d+) días?( \d+ h)?$`)
	avisoMeses      = map[string]string{"ene": "Jan", "feb": "Feb", "mar": "Mar", "abr": "Apr", "may": "May", "jun": "Jun", "jul": "Jul", "ago": "Aug", "sep": "Sep", "oct": "Oct", "nov": "Nov", "dic": "Dec"}
)

// avisoDato traduce un dato de una frase: otra forma conocida, una fecha o una duración. Lo demás, tal cual.
func avisoDato(formas []avisoLeida, l idioma.Lengua, s string, depth int) string {
	if rest := strings.TrimLeft(s, " \n"); rest != s && rest != "" { // una frase que se pegó detrás de otra
		return s[:len(s)-len(rest)] + avisoDato(formas, l, rest, depth)
	}
	if depth < 4 {
		for _, f := range formas {
			if m := f.entera.FindStringSubmatch(s); m != nil {
				return f.escribir(formas, l, m, depth)
			}
		}
	}
	if l != idioma.EN {
		return s
	}
	if out, ok := apiFijo(s); ok && depth > 0 {
		return out
	}
	if m := avisoFechaES.FindStringSubmatch(s); m != nil {
		out := avisoMeses[m[2]] + " " + m[1] + ", " + m[3] + m[4]
		if m[6] != "" {
			out += " at " + m[6] + " UTC"
		}
		return out
	}
	if m := avisoDuracionES.FindStringSubmatch(s); m != nil {
		if m[1] == "1" {
			return "1 day" + m[2]
		}
		return m[1] + " days" + m[2]
	}
	if depth < 3 && strings.Contains(s, ". ") { // varias frases en un solo dato
		if out, ok := avisoEntero(formas, l, s); ok {
			return out
		}
	}
	return s
}

func avisoEntero(formas []avisoLeida, l idioma.Lengua, s string) (string, bool) {
	for _, f := range formas {
		if m := f.entera.FindStringSubmatch(s); m != nil {
			return f.escribir(formas, l, m, 0), true
		}
	}
	return avisoSeguidas(formas, l, s)
}

// avisoSeguidas traduce s frase a frase; false, y s tal cual, si alguna no se reconoce.
func avisoSeguidas(formas []avisoLeida, l idioma.Lengua, s string) (string, bool) {
	var b strings.Builder
	for rest := s; rest != ""; {
		found := false
		for _, f := range formas {
			m := f.inicio.FindStringSubmatch(rest)
			if m == nil || m[0] == "" {
				continue
			}
			b.WriteString(f.escribir(formas, l, m, 0) + m[len(m)-1])
			rest, found = rest[len(m[0]):], true
			break
		}
		if !found {
			return s, false
		}
	}
	return b.String(), true
}

// AvisoGuardado es el título o el cuerpo de un aviso de esa clase en el idioma de ctx.
func AvisoGuardado(ctx context.Context, kind, s string) string {
	if s == "" {
		return s
	}
	if kind == "espejo-fallido" {
		if out := EntregaEGuardado(ctx, EntregaBEnvioGuardado(ctx, s)); out != s {
			return out
		}
	}
	formas := avisoFormas()[kind]
	if len(formas) == 0 {
		return s
	}
	l := idioma.Actual(ctx)
	switch kind {
	case "reparacion": // son frases seguidas: la forma entera se tragaría las demás en su último dato
		if out, ok := avisoSeguidas(formas, l, s); ok {
			return out
		}
	case "reversion": // la cifra de lo quitado va delante del motivo, que es de quien lo escribió
		for _, f := range formas {
			if m := f.inicio.FindStringSubmatch(s); m != nil && len(m[0]) < len(s) {
				return f.escribir(formas, l, m, 0) + m[len(m)-1] + s[len(m[0]):]
			}
		}
	}
	out, _ := avisoEntero(formas, l, s)
	return out
}

var avisoFrases = func() map[string][]avisoFrase {
	p := avisoES
	unido := func(partes ...avisoFrase) avisoFrase { return avisoUnido{make([]string, len(partes)-1), partes} }
	atasco := []avisoFrase{
		p("Nothing has landed for %s", "No entra nada desde hace %s"),
		p("The trunk has been red for %s", "El tronco lleva en rojo %s"),
		p("%d%% of what lands is being reverted", "Se revierte el %d %% de lo que entra"),
		p("%s: %d clashes in a row", "%s: %d choques seguidos"),
		p("#%d: %d attempts in a row without getting through", "#%d: %d intentos seguidos sin salir"),
		p("1 task waiting for a machine for %s", "1 tarea esperando máquina desde hace %s"),
		p("%d tasks waiting for a machine for %s", "%d tareas esperando máquina desde hace %s"),
		// Los cuerpos, por frases.
		p("There are %s and 1 land waiting its turn and %s. See in Swarm what is stuck and what waits for a person, and the land queue.", "Hay %s y 1 land esperando turno y %s. Mira en Enjambre lo atascado y lo que espera a una persona, y la cola de land."),
		p("There are %s and %d lands waiting their turn and %s. See in Swarm what is stuck and what waits for a person, and the land queue.", "Hay %s y %d lands esperando turno y %s. Mira en Enjambre lo atascado y lo que espera a una persona, y la cola de land."),
		p("There are %s and %s. See in Swarm what is stuck and what waits for a person, and the land queue.", "Hay %s y %s. Mira en Enjambre lo atascado y lo que espera a una persona, y la cola de land."),
		p("Incident %d: %s. See the suspects in Verification and whether the change was reverted.", "Incidente %d: %s. Mira en Verificación los sospechosos y si el cambio se revirtió."),
		p("Incident %d. See the suspects in Verification and whether the change was reverted.", "Incidente %d. Mira en Verificación los sospechosos y si el cambio se revirtió."),
		p("In the last hour: %s and %s. See in Verification which tests fail and whether several agents repeat the same mistake.", "En la última hora: %s y %s. Mira en Verificación qué pruebas fallan y si varios agentes repiten el mismo error."),
		p("No change to that file has landed since the first one (%s). Look at the land queue; it is usually fixed by leaving that file to a single agent or splitting the task another way.", "Desde el primero no ha entrado ningún cambio de ese archivo (%s). Mira la cola de land; suele arreglarse dejando ese archivo a un solo agente o repartiendo la tarea de otra forma."),
		p("No change to that file has landed since the first one. Look at the land queue; it is usually fixed by leaving that file to a single agent or splitting the task another way.", "Desde el primero no ha entrado ningún cambio de ese archivo. Mira la cola de land; suele arreglarse dejando ese archivo a un solo agente o repartiendo la tarea de otra forma."),
		p("Read the notes of each attempt in the issue before putting it back in the queue: it may lack context or be too big.", "Mira en el issue las notas de cada intento antes de devolverlo a la cola: quizá le falte contexto o sea demasiado grande."),
		p("The one waiting longest is “%s”, on @%d.", "La que más lleva es «%s», sobre @%d."),
		p("No machine of the project is connected: check the one that should be on.", "No hay ninguna máquina del proyecto conectada: mira la que tenía que estar encendida."),
		p("There are %s: open the run and see why they don’t take it.", "Hay %s: abre la ejecución y mira por qué no la toman."),
		p("Without a machine, each one expires after 24 hours.", "Sin máquina, cada una caduca a las 24 horas."),
		p("1 issue in the agent queue", "1 issue en la cola de agentes"), p("%d issues in the agent queue", "%d issues en la cola de agentes"),
		p("1 active agent", "1 agente activo"), p("%d active agents", "%d agentes activos"),
		p("1 active agent (%s)", "1 agente activo (%s)"), p("%d active agents (%s)", "%d agentes activos (%s)"),
		p("1 revert", "1 reversión"), p("%d reverts", "%d reversiones"),
		p("1 change landed", "1 cambio entrado"), p("%d changes landed", "%d cambios entrados"),
		p("1 change landed (%s)", "1 cambio entrado (%s)"), p("%d changes landed (%s)", "%d cambios entrados (%s)"),
		p("1 connected machine", "1 máquina conectada"), p("%d connected machines", "%d máquinas conectadas"),
		p("%s and %d more", "%s y %d más"),
	}
	cola := []avisoFrase{
		p("%s: the agent queue has no tasks left. Done: %d. Out of attempts: %d.", "%s: la cola de agentes quedó sin tareas. Terminadas: %d. Agotadas: %d."),
		p("%s: there is new work in the agent queue", "%s: hay trabajo nuevo en la cola de agentes"),
		p("%s: #%d used up its attempts in the agent queue and is waiting for a person", "%s: #%d agotó sus intentos en la cola de agentes y espera a una persona"),
		p("%s: #%d is back in the agent queue (%s)", "%s: #%d volvió a la cola de agentes (%s)"),
		p("its limit ran out: %s had it", "pasó su tope: lo tenía %s"), p("it expired: %s had it", "caducó: lo tenía %s"),
		p("@%d was reverted, by %s", "se revirtió @%d, de %s"), p("@%d was reverted", "se revirtió @%d"),
		p("its change @%d was reverted in @%d", "su cambio @%d se revirtió en @%d"),
		// Los motivos que guarda la cola (issues/cola_vuelta.go, cola.go): la ficha y la cola los pasan por aquí.
		p("its change @%d was reverted", "su cambio @%d se revirtió"),
		p("the change in another project that had closed it was reverted", "se revirtió el cambio de otro proyecto que lo había cerrado"),
		p("the time ran out without a note", "caducó el plazo sin dejar nota"),
		p("the time ran out; its state had been saved", "caducó el plazo; había guardado su estado"),
		p("the time of %s ran out", "caducó el plazo de %s"),
		p("it was taken away for going over its limit: %s", "se le quitó al pasar su tope: %s"),
		p("%s went over its limit", "pasó su tope %s"),
		p("declared tokens %d of %d; %d of %d minutes", "tokens declarados %d de %d; %d de %d minutos"),
		IssuesETopeTokens, IssuesETopeMinutos,
		p("its fix is back in place", "su arreglo volvió a quedar puesto"),
		p("it was taken off the queue", "se sacó de la cola"),
		p("%s can no longer work on the project", "%s ya no puede trabajar en el proyecto"),
		p("it expired: its proposal #%d has gone %d days without another person looking at it", "caducó: su propuesta #%d lleva %d días sin que otra persona la mire"),
		p("it expired: its proposal #%d landed without closing the issue", "caducó: su propuesta #%d entró sin cerrar el issue"),
		p("it expired: its proposal #%d was closed without landing", "caducó: su propuesta #%d se cerró sin entrar"),
		p("%s released it", "lo soltó %s"), p("%s handed it over", "lo dejó de relevo %s"), p("a person took it from %s", "una persona se lo quitó a %s"),
	}
	despliegue := []avisoFrase{
		EntregaBAvEspera, EntregaBAvSigue, EntregaBVolverA, EntregaBAvAtrasAuto, EntregaBAvSinVisto, EntregaBAvYaSePuede,
		EntregaBAvVistoPara, EntregaBAvCancelado, EntregaBAvFallo, EntregaBAvEn, EntregaBArregloYa, EntregaBSePuso,
		EntregaBAvLoPidio, EntregaBAvLoPidioGuion, EntregaBAvLleva, EntregaBAvRetira, EntregaBAvLoApunto,
	}
	tareas := []avisoFrase{
		EntregaATareaEspera, EntregaATareaAprobada, EntregaATareaSinAprobar, EntregaATareaFallo, EntregaATareaCaduco,
		EntregaATareaPerdida, EntregaALaApruebaAdmin, EntregaAYaSePuede, EntregaARetiroAceptacion,
	}
	ejecucion := []avisoFrase{
		p("A newer one of group “%s” replaced it, on @%d.", "La sustituyó una más nueva del grupo «%s», sobre @%d."),
		p("A newer one replaced it, on @%d.", "La sustituyó una más nueva, sobre @%d."),
		p("@%d was reverted before it started.", "@%d se revirtió antes de empezar."),
		p("The task definition can no longer be read as it was requested.", "La definición de la tarea ya no se puede leer como se pidió."),
		p("The parameters no longer fit the task.", "Los parámetros ya no encajan con la tarea."),
		p("“%s” didn’t succeed on @%d.", "«%s» no salió bien en @%d."),
		p("The project is archived.", "El proyecto está archivado."),
		p("Nobody who administers has accepted this definition: it doesn’t run by itself.", "Nadie que administre tiene aceptada esta definición: no corre sola."),
		p("Nobody who administers has accepted this definition: an agent doesn’t run it.", "Nadie que administre tiene aceptada esta definición: un agente no la ejecuta."),
		p("Whoever launched it can no longer run it.", "Quien la lanzó ya no puede ejecutarla."),
		p("The agent was deactivated.", "El agente se desactivó."),
		p("The person responsible for the agent was deactivated.", "Se desactivó quien responde por el agente."),
		p("The account was deactivated.", "La cuenta se desactivó."),
		p("The account was deleted.", "La cuenta se borró."),
		p("The definition changed at the tip: only someone who administers the project runs the previous one.", "La definición cambió en la punta: la anterior solo la ejecuta quien administra el proyecto."),
		p("This installation’s jig can’t run tasks yet.", "El jig de esta instalación todavía no sabe ejecutar tareas."),
		p("jig can’t find that task at that @N.", "jig no encuentra esa tarea en ese @N."),
		p("jig rejected the task: %s", "jig rechazó la tarea: %s"),
		p("jig didn’t allow queuing the task.", "jig no permitió encolar la tarea."),
		p("24 hours passed without any machine taking it.", "Pasaron 24 horas sin que ninguna máquina la tomara."),
		p("24 hours passed without its turn to go out arriving.", "Pasaron 24 horas sin que le llegara el turno de salir."),
		p("jig no longer knows the job. It isn’t repeated by itself: check what was left done before launching it again.", "jig ya no conoce el trabajo. No se repite solo: revisa qué quedó hecho antes de lanzarlo otra vez."),
		p("It went over the time the task has.", "Se pasó del tiempo que la tarea tiene."),
		p("The machine stopped answering. It isn’t repeated by itself: check what was left done before launching it again.", "La máquina dejó de responder. No se repite sola: revisa qué quedó hecho antes de lanzarla otra vez."),
		p("jig canceled the job: the project changed in jig while it was waiting.", "jig canceló el trabajo: el proyecto cambió en jig mientras esperaba."),
		p("The secrets weren’t delivered.", "No se entregaron los secretos."),
		p("The secrets weren’t delivered: the task couldn’t be read in jig.", "No se entregaron los secretos: no se pudo leer la tarea en jig."),
		p("The secrets weren’t delivered: the task isn’t the one that was requested.", "No se entregaron los secretos: la tarea no es la que se pidió."),
		p("The secrets weren’t delivered: %s.", "No se entregaron los secretos: %s."),
		p("The log was cut: the project owner has no free space.", "El registro se cortó: el dueño del proyecto no tiene espacio libre."),
		EntregaCSecretoMaquina, EntregaCSecretoFalta, EntregaCSecretoNoSeAbre,
	}
	porQueCambio := []avisoFrase{
		p("%s (%s had closed it and a change in another project was reverted)", "%s (lo había cerrado %s y se revirtió un cambio de otro proyecto)"),
		p("%s (%s had closed it; %s was reverted in %s)", "%s (lo había cerrado %s; %s se revirtió en %s)"),
		p("%s (a change in another project)", "%s (un cambio de otro proyecto)"),
	}
	caducidad := []avisoFrase{
		p("@%s’s access to %s expires on %s", "El acceso de @%s a %s caduca el %s"),
		p("%s expired on %s", "%s caducó el %s"), p("%s expires on %s", "%s caduca el %s"),
		p("Your access to %s", "Tu acceso a %s"), p("@%s’s access to %s", "El acceso de @%s a %s"),
		p("The SCIM token “%s” of %s", "El token SCIM «%s» de %s"), p("The SSO client secret of %s", "El secreto del cliente SSO de %s"),
		p("The SAML provider certificate of %s", "El certificado del proveedor SAML de %s"), p("The SP certificate of %s", "El certificado del SP de %s"),
		p("The CI identity “%s” of %s", "La identidad de CI «%s» de %s"), p("Your token “%s”", "Tu token «%s»"),
		p("The token “%s” of @%s (%s)", "El token «%s» de @%s (%s)"), p("The token “%s” of @%s", "El token «%s» de @%s"),
		p("At that time the access ends and whatever relied on it is cut off.", "A esa hora deja de tener acceso y se corta lo que se apoyaba en él."),
		p("At that time they go back to the %s role, which they already had.", "A esa hora vuelve al rol de %s, que ya tenía."),
		p("You can change or remove the date in Settings → Who can → Access.", "Puedes cambiar o quitar la fecha en Ajustes → Quién puede → Acceso."),
		p("At that time it stops working.", "A esa hora deja de valer."),
		p("At that time the %s role remains, which was already there.", "A esa hora queda el rol de %s, que ya estaba."),
		p("If you need more time, ask there for it to be renewed.", "Si hace falta más tiempo, pide desde ahí que te lo renueven."),
		p("If it needs more time, ask whoever manages the project to change the date.", "Si hace falta más tiempo, pide a quien administra el proyecto que cambie la fecha."),
		p("Create another and change it in your identity provider before that date: after it, syncing stops.", "Crea otro y cámbialo en tu proveedor de identidad antes de esa fecha: después dejará de sincronizar."),
		p("The identity provider can no longer sync with it. Create another and change it there.", "El proveedor de identidad ya no puede sincronizar con él. Crea otro y cámbialo allí."),
		p("Maybe nobody can sign in with single sign-on any more. Change it in Organization → Sign-in and security → Security and do a test sign-in.", "Puede que ya nadie entre con inicio de sesión único. Cámbialo en Organización → Entrar y seguridad → Seguridad y haz una entrada de prueba."),
		p("Create another in your provider and paste it in Organization → Sign-in and security → Security before that date: after it, nobody will be able to sign in with SSO.", "Crea otro en tu proveedor y pégalo en Organización → Entrar y seguridad → Seguridad antes de esa fecha: después nadie podrá entrar con SSO."),
		p("Paste the new one in Organization → Sign-in and security → Security before that date: after it, nobody will be able to sign in with SSO.", "Pega el nuevo en Organización → Entrar y seguridad → Seguridad antes de esa fecha: después nadie podrá entrar con SSO."),
		p("Prepare and activate a new one in Organization → Sign-in and security → Security and load it into your provider.", "Prepara y activa uno nuevo en Organización → Entrar y seguridad → Seguridad y cárgalo en tu proveedor."),
		p("Renew it so your CI jobs keep getting tokens.", "Renuévala para que tus trabajos de CI sigan recibiendo tokens."),
		p("Your CI jobs no longer get tokens with it. Renew it if you still use it.", "Tus trabajos de CI ya no reciben tokens con ella. Renuévala si la sigues usando."),
		p("You can rotate it before: the old one keeps working for 24 hours at most so you can change it without breaks.", "Puedes rotarlo antes: el anterior sigue valiendo 24 horas como mucho para que lo cambies sin cortes."),
		p("It no longer works. If you still need it, create a new one.", "Ya no vale. Si lo sigues necesitando, crea uno nuevo."),
	}
	formas := map[string][]avisoFrase{
		"ejecucion":           ejecucion,
		"incidente":           {EntregaAIncidenteEn, EntregaAFrenaReversion},
		"incidente-cerrado":   {p("Incident closed in %s", "Incidente cerrado en %s")},
		"reparo":              {p("%s raised concerns about @%d", "%s dejó reparos en @%d")},
		"enjambre-atascado":   atasco,
		"enjambre-destrabado": append([]avisoFrase{p("It’s over: %s", "Ya pasó: %s")}, atasco...),
		"aprobacion": {
			p("%s is waiting for approval in %s (trunk %s)", "%s espera aprobación en %s (tronco %s)"),
			p("%s is waiting for approval in %s", "%s espera aprobación en %s"),
		},
		"parado": {
			p("%s has had no activity for more than %s in %s", "%s lleva más de %s sin actividad en %s"),
			p("%s has had no activity for more than %s", "%s lleva más de %s sin actividad"),
			p("Task: %s. Last activity %s ago.", "Tarea: %s. Última actividad hace %s."),
			p("Last activity %s ago.", "Última actividad hace %s."),
			p("A folder", "Una carpeta"),
		},
		"atascado": {
			p("The land queue of %s has spent %s on a batch compiling", "La cola de land de %s lleva %s con un lote compilando"),
			p("The land queue of %s has spent %s on a batch merging", "La cola de land de %s lleva %s con un lote uniéndose"),
			p("%s has been waiting more than %s for its turn in the queue of %s", "%s lleva más de %s esperando su turno en la cola de %s"),
			p("Batch of %s by %s, compiling.", "Lote de %s de %s, compilando."),
			p("Batch of %s by %s, merging.", "Lote de %s de %s, uniéndose."),
			p("1 land is waiting behind.", "1 land espera detrás."), p("%d lands are waiting behind.", "%d lands esperan detrás."),
			p("Its task: %s.", "Su tarea: %s."), p("A batch is running.", "Hay un lote en curso."), p("No batch is running.", "No hay ningún lote en curso."),
			p("1 change", "1 cambio"), p("%d changes", "%d cambios"),
		},
		"historia": {
			p("Git history was uploaded to %s", "Se subió historia de git a %s"), p("History was uploaded to %s", "Se subió historia a %s"),
			p("In came %s.", "Entró %s."),
			p("It is brought-in history: it closes no issues, notifies nobody it mentions and adds activity to no one.", "Es historia traída: no cierra issues, no avisa a quien menciona y no suma actividad a nadie."),
			p("from @%d to @%d", "de @%d a @%d"),
		},
		"reparacion": {
			p("%s: %s is repairing it", "%s: lo repara %s"), p("%s: still not repaired", "%s: sigue sin reparar"), p("%s: needs repair", "%s: falta repararlo"),
			p("@%d broke trunk %s of %s", "@%d rompió el tronco %s de %s"), p("@%d broke the trunk of %s", "@%d rompió el tronco de %s"),
			p("@%d was reverted on trunk %s of %s", "@%d se revirtió en el tronco %s de %s"), p("@%d was reverted in %s", "@%d se revirtió en %s"),
			p("The approved change %s by %s no longer merges into trunk %s of %s", "El cambio aprobado %s de %s ya no se une al tronco %s de %s"),
			p("The approved change %s by %s no longer merges into %s", "El cambio aprobado %s de %s ya no se une a %s"),
			p("%s has it until %s.", "Lo tiene %s hasta el %s."), p("%s has it.", "Lo tiene %s."),
			p("Nobody has repaired it: it is now up to whoever is responsible for %s.", "Nadie lo ha reparado: ahora es cosa de quien responde por %s."),
			p("It is up to %s; nobody else can take it until %s.", "Le toca a %s; nadie más puede tomarlo hasta el %s."),
			p("Whoever is responsible for %s can take it.", "Lo puede tomar quien responde por %s."),
			p("Opened on %s; expires on %s.", "Abierto el %s; caduca el %s."), p("Failing: %s.", "Fallan: %s."),
			plantilla("The revert removed 1 file.", "La reversión quitó 1 archivo."), plantilla("The revert removed %d files.", "La reversión quitó %d archivos."),
		},
		"reversion": {
			EntregaDServerReverted,
			plantilla("The revert removed 1 file.", "La reversión quitó 1 archivo."), plantilla("The revert removed %d files.", "La reversión quitó %d archivos."),
			p("%s not reverted in %s: decide whether to undo it", "%s sin revertir en %s: decide si se deshace"),
			p("%s of %s was reverted in @%d, but @%d brings part of it back", "%s de %s se revirtió en @%d, pero @%d vuelve a traer parte"),
			p("The verifier suspects this change and does not revert it on its own.", "El verificador sospecha de este cambio y no lo revierte solo."),
			p("Failing: %s", "Falla: %s"),
		},
		"decision": {
			p("%s approved: it landed as @%d", "%s aprobado: ya entró como @%d"), p("%s approved: it landed as @%d", "%s aprobada: ya entró como @%d"),
			p("%s approved: it landed as %s@%d", "%s aprobado: ya entró como %s@%d"), p("%s approved: it landed as %s@%d", "%s aprobada: ya entró como %s@%d"),
			p("%s approved: it landed", "%s aprobado: ya entró"), p("%s approved: it landed", "%s aprobada: ya entró"),
			p("%s withdrawn without review", "%s retirado sin revisar"), p("%s withdrawn without review", "%s retirada sin revisar"),
			p("%s rejected", "%s rechazado"), p("%s rejected", "%s rechazada"),
			p("%s approved, but it could not land", "%s aprobado, pero no pudo entrar"), p("%s approved, but it could not land", "%s aprobada, pero no pudo entrar"),
			p("%s decided", "%s decidido"), p("%s decided", "%s decidida"),
			p("Change «%s»", "Cambio «%s»"), p("Change", "Cambio"), p("Proposal #%d", "Propuesta #%d"),
			p("%s lost its jig project", "%s perdió su proyecto de jig"),
			p("In jig that name is now another project. The record became private, writes nothing to jig and its mirror is paused.", "En jig ese nombre es ahora otro proyecto. El registro quedó privado, sin escribir en jig y con el espejo pausado."),
			p("In jig that name is now another project, already registered by another entry. The old record became private and its mirror is paused.", "En jig ese nombre es ahora otro proyecto, que ya tiene registrado otra fila. El registro viejo quedó privado y con el espejo pausado."),
			p("%s in %s", "%s en %s"),
		},
		"analisis-grave": {
			p("A new serious security result in %s", "Un resultado de seguridad grave nuevo en %s"),
			p("%d new serious security results in %s", "%d resultados de seguridad graves nuevos en %s"),
			p("In @%d, according to “%s”: %d critical and %d high. See them in Analysis.", "En @%d, según «%s»: %d de gravedad crítica y %d alta. Míralos en Análisis."),
			p("A new error in %s", "Un error nuevo en %s"), p("%d new errors in %s", "%d errores nuevos en %s"),
			p("In @%d, mostly according to “%s”. See them in Analysis.", "En @%d, sobre todo según «%s». Míralos en Análisis."),
			p("Coverage drops in %s", "Baja la cobertura en %s"),
			p("In @%d coverage (“%s”) is %s; in @%d it was %s.", "En @%d la cobertura («%s») es del %s; en @%d era del %s."),
		},
		"dependencia": {
			p("A serious flaw in a dependency", "Un fallo grave en una dependencia"), p("%d serious flaws in dependencies", "%d fallos graves en dependencias"),
			p("%s and %d more", "%s y %d más"),
		},
		"filtro": {
			p("%d new issues in the filter “%s”: %s", "%d issues nuevos en el filtro «%s»: %s"),
			p("%d new issue in the filter “%s”: %s", "%d issue nuevo en el filtro «%s»: %s"),
			p("%s and %d more", "%s y %d más"),
		},
		"vence": {p("#%d is due on %s: %s", "#%d vence el %s: %s"), p("#%d was due on %s: %s", "#%d venció el %s: %s")},
		"issue-abierto": {
			p("Issue #%d opened", "Issue #%d abierto"), p("It has the label “%s”.", "Lleva la etiqueta «%s»."),
			p("1 new issue: %s", "1 issue nueva: %s"), p("%d new issues: %s", "%d issues nuevas: %s"),
		},
		// Los de la conversación sobre un issue: el extracto es su título y, a veces, por qué.
		"closed":   porQueCambio,
		"reopened": porQueCambio,
		"unblocked": {
			p("%s (#%d no longer blocks it)", "%s (ya no lo bloquea #%d)"), p("%s (it is no longer blocked)", "%s (ya no está bloqueado)"),
		},
		"subs_done": {
			p("%s (the last sub-issue, #%d, was closed)", "%s (cerrado el último sub-issue, #%d)"),
			p("%s (all its sub-issues are closed)", "%s (cerrados todos sus sub-issues)"),
		},
		"sub_replaced":    {p("%s (%s is no longer its sub-issue)", "%s (%s ya no es sub-issue suyo)")},
		"dep_removed":     {p("%s (it no longer blocks %s)", "%s (ya no bloquea a %s)")},
		"cola-agentes":    cola,
		"agente-atascado": {p("%s: @%s says it is stuck", "%s: @%s dice que está atascado")},
		"pregunta": {
			p("%s asks (it is stopped): %s", "%s pregunta (está parado): %s"), p("%s asks: %s", "%s pregunta: %s"),
			p("You got an answer: %s", "Te respondieron: %s"),
			p("What you did without an answer is being corrected: %s", "Corrigen lo que hiciste sin respuesta: %s"),
			p("%s\n\nIf nobody answers before %s, it says it will do this:\n%s", "%s\n\nSi nadie contesta antes del %s, dice que hará esto:\n%s"),
		},
		"busqueda-nueva": {
			p("“%s” goes up from %d to %d lines in %s (@%d)", "«%s» sube de %d a %d líneas en %s (@%d)"),
			p("“%s” appears in %s (@%d)", "Aparece «%s» en %s (@%d)"),
			p("“%s”: %d new lines in %s (@%d)", "«%s»: %d líneas nuevas en %s (@%d)"),
		},
		"ruta-cambiada": {
			p("“%s” changed in %s (@%d)", "Cambió «%s» en %s (@%d)"),
			p("“%s” changed in %s: %d changes, the last one @%d", "Cambió «%s» en %s: %d cambios, el último @%d"),
			p("%s in %s (@%d)", "%s en %s (@%d)"),
			p("%s in %s: %d changes, the last one @%d", "%s en %s: %d cambios, el último @%d"),
			p("I couldn’t follow %s of %s: from now on I’ll tell you about any change to %s", "No pude seguir %s de %s: desde ahora te aviso por cualquier cambio de %s"),
			p("%s changed, where you were following %s", "Cambió %s, donde seguías %s"),
			p("%s moved from %s to %s", "Se movió %s de %s a %s"), p("%s of %s changed", "Cambió %s de %s"),
			EnjambreAgentesRutaLaLinea, EnjambreAgentesRutaLasLineas,
			p("I didn’t look at who uses it: there were too many notifications at once.", "No miré quién la usa: hubo demasiados avisos a la vez."),
			OrgBUsosNoMireTodos, OrgBUsosNinguno, OrgBUsosLaUsan, OrgBUsosPuedeMas,
		},
		"marcador-movido": {
			p("@%s was deleted (it was at @%d) in %s, by %s", "Se borró @%s (estaba en @%d) en %s, por %s"),
			p("@%s was deleted (it was at @%d) in %s", "Se borró @%s (estaba en @%d) en %s"),
			p("@%s was created at @%d in %s, by %s", "Se creó @%s en @%d en %s, por %s"),
			p("@%s was created at @%d in %s", "Se creó @%s en @%d en %s"),
			p("@%s moved from @%d to @%d in %s, by %s", "@%s se movió de @%d a @%d en %s, por %s"),
			p("@%s moved from @%d to @%d in %s", "@%s se movió de @%d a @%d en %s"),
		},
		"version-nueva": {
			p("The fix for #%d shipped in %s of %s", "El arreglo de #%d salió en %s de %s"),
			p("Version %s released in %s", "Versión %s publicada en %s"),
		},
		"presupuesto": {
			p("Token budget of %s: %s", "Presupuesto de tokens de %s: %s"),
			p("stopped", "frenado"), p("close to the limit", "cerca del tope"),
			p("%s of %s tokens used %s in “%s”. On reaching it %s will be held until a person lifts it.", "Van %s de %s tokens %s en «%s». Al llegar se frena a %s hasta que una persona lo levante."),
			p("this agent", "este agente"), p("the agents", "los agentes"),
			avisoUnido{[]string{" ", ". "}, []avisoFrase{EnjambrePartePresuProyectoLlego, EnjambrePartePresuCifras, EnjambrePartePresuProyectoFreno}},
			avisoUnido{[]string{" ", ". "}, []avisoFrase{EnjambrePartePresuAgenteLlego, EnjambrePartePresuCifras, EnjambrePartePresuAgenteFreno}},
			EnjambrePartePorDia, EnjambrePartePorSemana, EnjambrePartePorMes,
			p("%s in %s", "%s en %s"),
		},
		"tope-agente": {
			p("%s is stopped by a limit", "%s está parado por un tope"),
			EnjambreAccesoTopeArchivos, EnjambreAccesoTopeHora, OrgEIntentoCambioMayor, OrgECambioMayorQueTope,
			OrgEAvisoParoEnjambre, unido(OrgEAvisoParoEnjambreCuerpo, OrgEAvisoMotivo), OrgEAvisoParoEnjambreCuerpo,
			OrgEAvisoParadosToken, unido(OrgEAvisoParadosTokenCuerpo, OrgEAvisoMotivo), OrgEAvisoParadosTokenCuerpo,
		},
		"despliegue":   despliegue,
		"tarea-espera": tareas,
		"tarea-fallo":  tareas,
		"acceso": {
			CuentasEmpresaAvisoPide, CuentasEmpresaAvisoRenueva, CuentasEmpresaAvisoPideNota, CuentasEmpresaAvisoNoAcepto,
			CuentasEmpresaAvisoYaTienes, CuentasEmpresaAvisoContesto, CuentasEmpresaEntrarAvisoPide, CuentasEmpresaEntrarAvisoNo,
			CuentasEmpresaEntrarAvisoYa, CuentasEmpresaInvitaAvisoOrg, CuentasEmpresaInvitaAvisoProy, CuentasEmpresaInvitaAvisoAgOrg,
			CuentasEmpresaInvitaAvisoAgProy, CuentasEmpresaQuitadosAvisoTitulo, CuentasEmpresaQuitadosAvisoCuerpo,
			CuentasEmpresaPeticionTePiden, CuentasEmpresaPeticionQuierePasar, CuentasEmpresaPeticionRechazaron,
			CuentasEmpresaPeticionNoAcepto, CuentasDatosTeDieronAcceso, OrgETeDieronAcceso, OrgETePusoRol, OrgCTeAnadieronOrg,
			OrgCAvisoPideEntrar, OrgCAvisoFichaEquipo, OrgCAvisoPideSumar, OrgCAvisoUnaPersona, OrgCAvisoNoAceptaron,
			OrgCAvisoNoSumaron, OrgCAvisoYaEstas, OrgCAvisoContesto, EnjambreAgentesDuenoPropone, RevisionAgentesTraspasoAvisoPiden,
			RevisionAgentesTraspasoAvisoPidenCuerpo, RevisionAgentesTraspasoAvisoAceptaron,
			RevisionAgentesTraspasoAvisoAceptaronCuerpo, RevisionTroncoAccesosTitulo, RevisionTroncoAccesosCuerpo,
		},
		"reporte":            {OrgEAvisoReporte, OrgDCommentOn, OrgDDescriptionOf},
		"apelacion":          {OrgEAvisoApela},
		"sancion":            {OrgEAvisoSancion},
		"apelacion-resuelta": {OrgEAvisoApelacionRechazada, OrgEAvisoApelacionAceptada},
		"bloqueo-org":        {OrgFBlockedTitle, OrgFBlockedBody},
		// Los que escriben los disparadores de la base, siempre en español.
		"retirada": {
			p("Something of yours was hidden", "Se ocultó un texto tuyo"),
			p("A discussion of yours was hidden", "Se ocultó una discusión tuya"),
			p("A wiki image of yours was hidden", "Se ocultó una imagen tuya de la wiki"),
			p("A snippet of yours was hidden", "Se ocultó un fragmento tuyo"),
			p("A comment of yours on a snippet was hidden", "Se ocultó un comentario tuyo en un fragmento"),
			p("A project of your organization was hidden", "Se ocultó un proyecto de tu organización"),
			p("A project’s description and topics were removed", "Se retiraron la descripción y los temas de un proyecto"),
			p("Your public profile details were removed", "Se retiraron los datos públicos de tu perfil"),
			p("A list’s name and description were removed", "Se retiraron el nombre y la descripción de una lista"),
			p("A collection’s name and description were removed", "Se retiraron el nombre y la descripción de una colección"),
			p("Your offer to help was hidden", "Se ocultó tu ofrecimiento de ayuda"),
			p("Content was removed from your organization’s page", "Se retiró contenido de la página de tu organización"),
			p("%d things of yours were hidden or removed", "Se ocultaron o retiraron %d cosas tuyas"),
			p("See the reason. If you disagree, you can appeal once.", "Mira el motivo. Si no estás de acuerdo, puedes apelar una vez."),
		},
		"retirada-resuelta": {
			p("We reviewed your appeal: it was restored", "Revisamos tu apelación: se restauró"),
			p("We reviewed your appeal: the decision stands", "Revisamos tu apelación: se mantiene"),
		},
		"reporte-revisado": {
			p("We reviewed something you reported", "Revisamos algo que reportaste"),
			p("We reviewed %d things you reported", "Revisamos %d cosas que reportaste"),
			p("See what came of it.", "Mira en qué quedó."),
		},
		"espejo-fallido": {
			p("A push to a repository was paused in %s", "Se pausó el envío a un repositorio de %s"),
			p("A push to a repository is failing in %s", "Falla el envío a un repositorio de %s"),
		},
		"reporte-seguridad": {
			EnjambreAgentesReporteNuevo, EnjambreAgentesReporteMensaje, EnjambreAgentesReporteRespuesta, EnjambreAgentesReporteEstado,
			EnjambreAgentesReportePublicado,
		},
		"caducidad": caducidad,
	}
	return formas
}()

var avisoFormas = sync.OnceValue(func() map[string][]avisoLeida {
	out := make(map[string][]avisoLeida, len(avisoFrases))
	for kind, list := range avisoFrases {
		// Primero como se guarda casi siempre; después, en inglés (lo que se escribió sin nadie delante).
		for _, l := range []idioma.Lengua{idioma.ES, idioma.EN} {
			for _, f := range list {
				if _, fixed := f.(avisoFijo); !fixed || l == idioma.ES {
					out[kind] = append(out[kind], avisoLeer(f, l))
				}
			}
		}
	}
	return out
})
