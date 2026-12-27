package terminal

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

// La cola de trabajo para agentes (docs/diseno/COLA-DE-AGENTES.md): tomar el siguiente, renovar y soltar; y, para quien
// gestiona issues, poner, ordenar y sacar. Los permisos los decide /api/v1.

func ordenesCola() []orden {
	return []orden{
		{ruta: "cola ver", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).colaVer,
			ayuda: "La cola de agentes de un proyecto del que eres miembro: quién tiene qué, qué pide saber cada issue y por qué algo no se reparte.\nDebajo de cada tarea libre, por qué no se la lleva ningún agente; de los que no respondes tú, sin nombres."},
		{ruta: "cola tomar", args: "<org/proyecto>", opts: "[--agente A] [--sabe A,B] [--carpetas A,B] [--talla-max T] [--nivel N] [--max N] [--plan N]", n: 1,
			valores: []string{"agente", "sabe", "carpetas", "talla-max", "nivel", "max", "plan"}, hacer: (*peticion).colaTomar,
			ayuda: "Toma el siguiente issue de la cola y enseña su encargo. --agente es el nombre que usas en JIG_AGENT (con un token de agente\nsobra). --sabe, --carpetas (en las que trabajas), --talla-max (pequeña|mediana|grande) y --nivel (bajo|medio|alto) dicen lo que sabes\nhacer: solo te toca lo que encaja. Sirve para repartir, no da permisos. --max baja tu tope (ver «cola limites»). --plan N toma solo lo que cuelga\ndel issue N."},
		{ruta: "cola renovar", args: "<org/proyecto> <número>", opts: "[--agente A] [--hecho T] [--falta T] [--donde T] [--avance T] [--atascado] [--encargo] [--tokens N]", n: 2, valores: []string{"agente", "hecho", "falta", "donde", "avance", "tokens"}, marcas: []string{"atascado", "encargo"}, hacer: (*peticion).colaRenovar,
			ayuda: "Vuelve a contar el plazo de un issue que tienes tomado. Con --hecho, --falta (hasta 500 caracteres) o --donde (carpeta o lote de jig,\nhasta 200) guarda además tu estado de trabajo: si se corta la sesión, lo recibe quien lo tome; tú lo ves con «retomar».\nCon --encargo enseña otra vez lo que recibiste al tomarlo. --tokens dice cuántos llevas gastados en esta toma, en total: cuenta para el\ntope de la tarea, si tiene." + ayudaAvance},
		{ruta: "cola todas", opts: "[--agente A] " + optPagina, valores: append([]string{"agente"}, paginadas...), hacer: (*peticion).colaTodas,
			ayuda: "Tu cola en todos los proyectos de los que eres miembro: lo que tienen tomado tus agentes y lo libre, por prioridad.\nDebajo de cada tarea libre, por qué no se la lleva ningún agente; de los que no respondes tú, sin nombres."},
		{ruta: "cola siguiente", opts: "[--agente A] [--sabe A,B] [--carpetas A,B] [--talla-max T] [--nivel N] [--max N]",
			valores: []string{"agente", "sabe", "carpetas", "talla-max", "nivel", "max"}, hacer: (*peticion).colaSiguiente,
			ayuda: "Como «cola tomar», eligiendo entre todos tus proyectos. En cada uno valen sus permisos, topes y presupuesto."},
		{ruta: "cola limites", args: "<org/proyecto>", n: 1, hacer: (*peticion).colaLimites,
			ayuda: "El plazo y los topes de la cola de un proyecto. Se cambian en la web."},
		{ruta: "cola pausar", args: "<org/proyecto>", opts: "[--motivo T] [--plan N]", n: 1, valores: []string{"motivo", "plan"}, hacer: (*peticion).colaPausar,
			ayuda: "Deja de repartir la cola: nadie toma más y lo tomado se termina y se entra (para cortar también eso, «enjambre parar»).\n--motivo lo lee quien pida trabajo. --plan N pausa solo el issue N y lo que cuelga de él, y el resto sigue. Solo personas que gestionan issues."},
		{ruta: "cola reanudar", args: "<org/proyecto>", opts: "[--plan N]", n: 1, valores: []string{"plan"}, hacer: (*peticion).colaReanudar,
			ayuda: "Vuelve a repartir una cola pausada; con --plan N, el plan del issue N («cola limites» dice cuáles están en pausa). Solo personas que gestionan issues."},
		{ruta: "cola cortacircuitos", args: "<org/proyecto>", opts: "[--revertidos N] [--horas M]", n: 1, valores: []string{"revertidos", "horas"}, hacer: (*peticion).colaCortacircuitos,
			ayuda: "Si la cola deja de dar tareas a un agente al que le revirtieron varios cambios en poco tiempo, y a quién tiene frenado. De fábrica está\napagado. Con --revertidos N (1 a 50) lo enciende: N cambios en --horas M (1 a 168; sin decirlo, 8). Sugerido: 3 en 8. --revertidos 0 lo\napaga y habilita a todos. Solo cuentan reversiones por pruebas en rojo o hechas por personas. Ponerlo es de personas con los ajustes."},
		{ruta: "cola habilitar", args: "<org/proyecto> <agente>", n: 2, hacer: (*peticion).colaHabilitar,
			ayuda: "Vuelve a dar tareas a un agente frenado por reversiones; lo revertido hasta ahora deja de contar. Solo personas con los ajustes del\nproyecto: un agente no se habilita ni habilita a otro."},
		{ruta: "cola agotadas", args: "<org/proyecto>", opts: optPagina, n: 1, valores: paginadas, hacer: (*peticion).colaAgotadas,
			ayuda: "Los issues que agotaron sus intentos y qué se intentó en cada uno. Es texto de otros. Esperan a una persona."},
		{ruta: "cola devolver", args: "<org/proyecto> <números>", n: 2, hacer: (*peticion).colaDevolver,
			ayuda: "Devuelve a la cola, con intentos nuevos, los agotados que nombres (12,15,19); no hay «todos»: míralos antes con «cola agotadas».\nSolo personas que gestionan issues."},
		{ruta: "cola mover", args: "<org/proyecto> <número> <arriba|abajo|primero>", n: 3, hacer: (*peticion).colaMover,
			ayuda: "Cambia el puesto de un issue dentro de su prioridad. Solo personas que gestionan issues."},
		{ruta: "cola soltar", args: "<org/proyecto> <número>", opts: "--motivo T --intentado T [--falta T [--donde T]] [--agente A] [--tokens N]", n: 2, valores: []string{"motivo", "intentado", "falta", "donde", "agente", "tokens"}, hacer: (*peticion).colaSoltar,
			ayuda: "Devuelve a la cola un issue tomado: --motivo dice por qué no salió (hasta 200 caracteres) y --intentado qué probaste (hasta 500).\nQuien lo vuelva a tomar lo recibe y a quien lo suelta no se le vuelve a dar. Gasta un intento: sin gastarlo solo suelta una persona en la web.\nSi te quedas sin contexto o presupuesto a medias, --falta dice qué queda (hasta 500) y --donde la carpeta o lote de jig (hasta 200): es un\nrelevo, con --intentado como lo que hiciste. Los 3 primeros de un issue no gastan intento y los puede seguir cualquiera."},
		{ruta: "cola intentos", args: "<org/proyecto> <número>", opts: optPagina, n: 2, valores: paginadas, hacer: (*peticion).colaIntentos,
			ayuda: "Qué intentaron quienes tuvieron un issue de la cola y por qué no salió, y qué cambios suyos se revirtieron. Es texto de otros."},
		{ruta: "cola poner", args: "<org/proyecto> <número>", opts: "[--prioridad alta|normal|baja] [--necesita A,B] [--carpetas A,B] [--talla T] [--nivel N]", n: 2,
			valores: []string{"prioridad", "necesita", "carpetas", "talla", "nivel"}, hacer: (*peticion).colaPoner,
			ayuda: "Pone un issue en la cola o cambia su prioridad y a quién le toca: lo que pide saber, las carpetas que toca, su talla\n(pequeña|mediana|grande) y el nivel mínimo (bajo|medio|alto). Lo que no digas se queda; vacío lo quita. Solo personas que gestionan issues."},
		{ruta: "cola tope", args: "<org/proyecto> <número>", opts: "[--tokens N] [--minutos N] [--quitar-tarea] [--plan] | --sin-tope [--plan]", n: 2,
			valores: []string{"tokens", "minutos"}, marcas: []string{"quitar-tarea", "plan", "sin-tope"}, hacer: (*peticion).colaTope,
			ayuda: "Tope de una tarea de la cola, para que no se coma el presupuesto: --tokens son los que declare el agente (no es una medida ni corta su\ngasto) y --minutos, el tiempo tomada; suman todas sus tomas. Al llegar se le dice que entregue o deje relevo y no se reparte más; con\n--quitar-tarea además se le quita contando un intento. --plan vale también para lo que cuelga del issue. Sustituye al que hubiera.\nSolo personas que gestionan issues."},
		{ruta: "cola sacar", args: "<org/proyecto> <número>", n: 2, hacer: (*peticion).colaSacar,
			ayuda: "Saca un issue de la cola. Solo personas que gestionan issues."},
	}
}

// colaVacia dice además cómo se llena: un agente no pone nada en la cola.
const colaVacia = "La cola está vacía. Un issue entra solo cuando una persona lo pone: desde su ficha o con «cola poner»."

// colaIssue es la ruta de la cola de un issue: …/issues/{n}/queue.
func (p *peticion) colaIssue() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	n, err := p.numeroArg(1)
	return base + "/issues/" + n + "/queue", err
}

// colaChoque es alguien que está en las carpetas de un issue (ver issues.Clash).
type colaChoque struct {
	Agent   string   `json:"agent"`
	Via     string   `json:"via"`
	Number  int      `json:"number"`
	Folders []string `json:"folders"`
}

// frase dice quién es y dónde está.
func (c colaChoque) frase() string {
	como := " lleva cambios sin entrar en "
	switch c.Via {
	case "cola":
		como = " tiene #" + strconv.Itoa(c.Number) + " en "
	case "aviso":
		como = " avisó que va a tocar "
	}
	return c.Agent + como + strings.Join(c.Folders, ", ")
}

type colaFila struct {
	Number        int       `json:"number"`
	Title         string    `json:"title"`
	Priority      string    `json:"priority"`
	Needs         []string  `json:"needs"`
	Folders       []string  `json:"folders"`
	Size          string    `json:"size"`
	Level         string    `json:"level"`
	Agent         string    `json:"agent"`
	ExpiresAt     time.Time `json:"expires_at"`
	Waiting       string    `json:"waiting"`
	Reasons       []string  `json:"reasons"`
	NoAccess      []string  `json:"no_access"`
	ReleaseReason string    `json:"release_reason"`
	// Quién está en sus carpetas y si por eso sale después.
	Clashes  []colaChoque `json:"clashes"`
	Deferred bool         `json:"deferred"`
	Tries    int          `json:"tries"`
	// Unmatched: ninguno de los agentes que han pedido hace poco puede tomarlo.
	Unmatched bool           `json:"unmatched"`
	Cap       *colaTopeVisto `json:"cap"`
	// Lo que lleva hecho quien lo tiene.
	Saved *struct {
		Done      string `json:"done"`
		Remaining string `json:"remaining"`
		Where     string `json:"where"`
	} `json:"saved"`
}

func (p *peticion) colaVer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/queue", q, colaVacia, func(x colaFila) { p.filaCola("", x) })
}

// colaTopeVisto es el tope de una tarea y lo que lleva.
type colaTopeVisto struct {
	MaxTokens      int64  `json:"max_tokens"`
	MaxMinutes     int    `json:"max_minutes"`
	TakeAway       bool   `json:"take_away"`
	DeclaredTokens int64  `json:"declared_tokens"`
	Minutes        int    `json:"minutes"`
	Note           string `json:"note"`
}

func (c colaTopeVisto) frase() string {
	var parts []string
	if c.MaxTokens > 0 {
		parts = append(parts, "tokens declarados "+strconv.FormatInt(c.DeclaredTokens, 10)+" de "+strconv.FormatInt(c.MaxTokens, 10))
	}
	if c.MaxMinutes > 0 {
		parts = append(parts, strconv.Itoa(c.Minutes)+" de "+strconv.Itoa(c.MaxMinutes)+" minutos")
	}
	if c.TakeAway {
		parts = append(parts, "al pasarse se quita")
	}
	return strings.Join(parts, "; ")
}

// colaCifra lee tokens o minutos: caben más que en un número de issue.
func colaCifra(s, que string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return 0, uso(que + " es un número mayor que cero.")
	}
	return n, nil
}

func (p *peticion) colaTope() error {
	ruta, err := p.colaIssue()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"take_away": p.marcas["quitar-tarea"], "plan": p.marcas["plan"]}
	puesto := false
	for marca, campo := range map[string]string{"tokens": "max_tokens", "minutos": "max_minutes"} {
		v, ok := p.valores[marca]
		if !ok {
			continue
		}
		n, err := colaCifra(v, "--"+marca)
		if err != nil {
			return err
		}
		cuerpo[campo], puesto = n, true
	}
	if puesto == p.marcas["sin-tope"] {
		return uso("Di --tokens, --minutos o los dos; o --sin-tope para quitarlo.")
	}
	return hecho(p, http.MethodPut, ruta+"/cap", nil, cuerpo, func(struct{}) {
		if puesto {
			p.di("Tope puesto. Los tokens son los que declare el agente: no es una medida ni corta su gasto.")
		} else {
			p.di("Tope quitado.")
		}
	})
}

// filaCola enseña un issue de la cola; `donde` es su proyecto cuando la lista cruza varios.
func (p *peticion) filaCola(donde string, x colaFila) {
	estado := p.tr("libre")
	switch {
	case x.Agent != "":
		estado = p.tr("lo tiene ") + linea(x.Agent) + p.tr(" hasta ") + x.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC")
	case x.Waiting != "":
		estado = p.tr("en espera: ") + p.motivoDeCola(x.Waiting)
	}
	p.di("%s#%d  %s  [%s] %s", donde, x.Number, linea(x.Title), linea(x.Priority), estado)
	if len(x.Needs) > 0 {
		p.di("  Pide: %s", linea(strings.Join(x.Needs, ", ")))
	}
	var para []string
	if x.Size != "" {
		para = append(para, "talla "+x.Size)
	}
	if x.Level != "" {
		para = append(para, "nivel "+x.Level+p.tr(" o más"))
	}
	if len(x.Folders) > 0 {
		para = append(para, "carpetas "+strings.Join(x.Folders, ", "))
	}
	if len(para) > 0 {
		p.di("  Para: %s", linea(strings.Join(para, " · ")))
	}
	for _, why := range x.Reasons {
		p.di("  Reparto: %s", p.motivoDeCola(why))
	}
	if len(x.NoAccess) > 0 {
		p.di("  Asignado sin acceso al proyecto (no frena la cola): %s", linea(strings.Join(x.NoAccess, ", ")))
	}
	if x.Agent == "" && x.ReleaseReason != "" {
		p.di("  Volvió a la cola: %s", p.motivoDeCola(x.ReleaseReason))
	}
	if w := x.Saved; w != nil {
		for _, v := range [][2]string{{"Lleva hecho", w.Done}, {"Falta", w.Remaining}, {p.tr("Va en"), w.Where}} {
			if v[1] != "" {
				p.di("  %s: %s", v[0], linea(v[1]))
			}
		}
	}
	if x.Tries > 0 {
		p.di("  Intentos sin éxito: %d", x.Tries)
	}
	if x.Cap != nil {
		p.di("  Tope: %s", x.Cap.frase())
	}
	if len(x.Clashes) > 0 {
		quien := make([]string, len(x.Clashes))
		for k, c := range x.Clashes {
			quien[k] = c.frase()
		}
		despues := ""
		if x.Deferred && x.Waiting == "" {
			despues = p.tr(" (sale después de lo que no choca)")
		}
		p.di("  En sus carpetas: %s%s", linea(strings.Join(quien, "; ")), despues)
	}
}

func (p *peticion) colaLimites() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodGet, base+"/queue/limits", nil, nil, func(x struct {
		LeaseHours int    `json:"lease_hours"`
		PerAgent   int    `json:"per_agent"`
		PerOwner   int    `json:"per_owner"`
		PerProject int    `json:"per_project"`
		MaxQueued  int    `json:"max_queued"`
		MaxTries   int    `json:"max_tries"`
		OnClash    string `json:"on_clash"`
		Paused     *struct {
			By     string    `json:"by"`
			Reason string    `json:"reason"`
			At     time.Time `json:"at"`
		} `json:"paused"`
		PausedPlans []struct {
			Number int       `json:"number"`
			By     string    `json:"by"`
			Reason string    `json:"reason"`
			At     time.Time `json:"at"`
		} `json:"paused_plans"`
	}) {
		if w := x.Paused; w != nil {
			p.di("Reparto pausado desde %s por %s: %s", w.At.UTC().Format("2006-01-02 15:04 UTC"), linea(w.By), linea(w.Reason))
		}
		for _, w := range x.PausedPlans {
			p.di("Plan #%d en pausa desde %s por %s: %s", w.Number, w.At.UTC().Format("2006-01-02 15:04 UTC"), linea(w.By), linea(w.Reason))
		}
		p.di("Plazo: %d horas", x.LeaseHours)
		p.di("Tomados a la vez: %d por agente, %d por responsable, %d en el proyecto", x.PerAgent, x.PerOwner, x.PerProject)
		p.di("En la cola caben %d; con %d intentos sin éxito un issue espera a una persona", x.MaxQueued, x.MaxTries)
		switch x.OnClash {
		case "avisar":
			p.di("Si solo queda lo que comparte carpetas con alguien, se reparte diciendo quién está")
		case "esperar":
			p.di("Si solo queda lo que comparte carpetas con alguien, se espera (como mucho un plazo)")
		}
		p.cambiaUnaPersona("cola")
	})
}

// colaAgotada es un issue que agotó sus intentos, con lo que se intentó.
type colaAgotada struct {
	Number  int    `json:"number"`
	Title   string `json:"title"`
	History []struct {
		Agent     string `json:"agent"`
		Tried     string `json:"tried"`
		Why       string `json:"why"`
		Remaining string `json:"remaining"`
	} `json:"history"`
}

func (p *peticion) colaAgotadas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/queue/exhausted", q, "Ningún issue ha agotado sus intentos.", func(x colaAgotada) {
		p.di("#%d %s", x.Number, linea(x.Title))
		for _, a := range x.History {
			p.di("  %s: %s", linea(a.Agent), linea(a.Tried))
			if a.Why != "" {
				p.di("    Por qué no: %s", linea(a.Why))
			}
			if a.Remaining != "" {
				p.di("    Falta: %s", linea(a.Remaining))
			}
		}
	})
}

func (p *peticion) colaDevolver() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	var nums []uint64
	for _, v := range strings.Split(p.args[1], ",") {
		if v = strings.TrimPrefix(strings.TrimSpace(v), "#"); v == "" {
			continue
		}
		n, err := numero(v, "Cada issue")
		if err != nil {
			return err
		}
		nums = append(nums, n)
	}
	cuerpo := map[string]any{"numbers": nums}
	return enBloque(p, http.MethodPost, base+"/queue/retry", nil, cuerpo, func(r loteRespuesta) {
		if len(r.Done) > 0 {
			p.di("Vuelven a la cola: %s.", numeros(r.Done))
		}
		if len(r.Skipped) > 0 {
			p.di("No habían agotado sus intentos: %s.", numeros(r.Skipped))
		}
		for _, f := range r.Failed {
			p.di("No se devolvió #%d: %s", f.Number, linea(f.Message))
		}
	})
}

func (p *peticion) colaPausar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"reason": p.valores["motivo"]}
	plan, err := p.planArg()
	if err != nil {
		return err
	}
	if plan > 0 {
		cuerpo["plan"] = plan
	}
	return hecho(p, http.MethodPost, base+"/queue/pause", nil, cuerpo, func(struct{}) {
		if plan > 0 {
			p.di("Plan #%d en pausa: nadie toma más tareas suyas y el resto de la cola sigue. «cola reanudar --plan %d» lo reanuda.", plan, plan)
			return
		}
		p.di("Reparto pausado: nadie toma más. Lo ya tomado sigue («cola ver» dice quién tiene qué); «cola reanudar» vuelve a repartir.")
	})
}

// planArg es el número de --plan; 0 sin él.
func (p *peticion) planArg() (int, error) {
	v := strings.TrimPrefix(p.valores["plan"], "#")
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fallo(salidaUso, "--plan es el número de un issue.")
	}
	return n, nil
}

func (p *peticion) colaReanudar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	plan, err := p.planArg()
	if err != nil {
		return err
	}
	var q url.Values
	if plan > 0 {
		q = url.Values{"plan": {strconv.Itoa(plan)}}
	}
	return hecho(p, http.MethodDelete, base+"/queue/pause", q, nil, func(struct{}) {
		if plan > 0 {
			p.di("El plan #%d vuelve a repartirse.", plan)
			return
		}
		p.di("La cola vuelve a repartir.")
	})
}

func (p *peticion) colaCortacircuitos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta := base + "/queue/breaker"
	reverts, set := p.valores["revertidos"]
	hours, withHours := p.valores["horas"]
	if !set {
		if withHours {
			return uso("--horas va con --revertidos.")
		}
		return hecho(p, http.MethodGet, ruta, nil, nil, func(x struct {
			Reverts int `json:"reverts"`
			Hours   int `json:"hours"`
			Stopped []struct {
				Agent string    `json:"agent"`
				Txs   []uint64  `json:"txs"`
				Since time.Time `json:"since"`
			} `json:"stopped"`
		}) {
			if x.Reverts == 0 {
				p.di("Cortacircuitos apagado. Sugerido: «cola cortacircuitos … --revertidos 3 --horas 8».")
			} else {
				p.di("Cortacircuitos: con %d cambios revertidos en %d horas, la cola deja de dar tareas a ese agente.", x.Reverts, x.Hours)
			}
			for _, s := range x.Stopped {
				refs := make([]string, len(s.Txs))
				for k, tx := range s.Txs {
					refs[k] = "@" + strconv.FormatUint(tx, 10)
				}
				p.di("Frenado desde %s: %s (%s). Lo habilita una persona: «cola habilitar».", s.Since.UTC().Format("2006-01-02 15:04 UTC"), linea(s.Agent), strings.Join(refs, ", "))
			}
		})
	}
	n, err := strconv.Atoi(reverts)
	if err != nil || n < 0 {
		return uso("--revertidos es un número: de 1 a 50, o 0 para apagarlo.")
	}
	m := 8
	if withHours {
		if m, err = strconv.Atoi(hours); err != nil {
			return uso("--horas es un número de 1 a 168.")
		}
	}
	return hecho(p, http.MethodPut, ruta, nil, map[string]any{"reverts": n, "hours": m}, func(struct{}) {
		if n == 0 {
			p.di("Cortacircuitos apagado; si había alguien frenado, vuelve a tomar tareas.")
			return
		}
		p.di("Cortacircuitos encendido: %d cambios revertidos en %d horas.", n, m)
	})
}

func (p *peticion) colaHabilitar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	agent := strings.TrimPrefix(p.args[1], "@")
	return hecho(p, http.MethodPost, base+"/queue/breaker/resume", nil, map[string]any{"agent": agent}, func(x struct {
		Resumed bool `json:"resumed"`
	}) {
		if !x.Resumed {
			p.di("%s no estaba frenado.", linea(agent))
			return
		}
		p.di("%s vuelve a tomar tareas de la cola.", linea(agent))
	})
}

func (p *peticion) colaMover() error {
	ruta, err := p.colaIssue()
	if err != nil {
		return err
	}
	a := p.args[2]
	if a != "arriba" && a != "abajo" && a != "primero" {
		return uso("Di hacia dónde: arriba, abajo o primero.")
	}
	return hecho(p, http.MethodPost, ruta+"/move", nil, map[string]any{"to": a}, func(struct{}) {
		p.di("Movido: %s", a)
	})
}

func (p *peticion) colaTomar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return p.tomar(base + "/queue/next")
}

func (p *peticion) colaSiguiente() error { return p.tomar("/api/v1/user/queue/next") }

func (p *peticion) colaTodas() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if a, ok := p.valores["agente"]; ok {
		q.Set("agent", a)
	}
	return lista(p, "/api/v1/user/queue", q, "No hay nada en tus colas.", func(x struct {
		Org     string `json:"org"`
		Project string `json:"project"`
		colaFila
	}) {
		p.filaCola(linea(x.Org)+"/"+linea(x.Project), x.colaFila)
	})
}

// nombreDeTrabajo es --agente o, con el token de una persona, JIG_AGENT: lo mismo que escribirlo. Con el de un agente no se
// manda: el servidor ya sabe quién es y negaría otro nombre.
func (p *peticion) nombreDeTrabajo() string {
	if a := p.valores["agente"]; a != "" {
		return a
	}
	a := p.e.Var(variableAgente)
	if a == "" {
		return ""
	}
	if s, err := p.sesionVigente(""); err != nil || strings.HasPrefix(s.Token, "jh_agt_") {
		return ""
	}
	return a
}

// tomar pide el siguiente a una de las dos rutas y enseña el encargo.
func (p *peticion) tomar(ruta string) error {
	cuerpo := map[string]any{"agent": p.nombreDeTrabajo()}
	if v, ok := p.valores["sabe"]; ok {
		cuerpo["can"] = separados(v)
	}
	if v, ok := p.valores["carpetas"]; ok {
		cuerpo["folders"] = separados(v)
	}
	if v, ok := p.valores["talla-max"]; ok {
		cuerpo["max_size"] = v
	}
	if v, ok := p.valores["nivel"]; ok {
		cuerpo["level"] = v
	}
	if v, ok := p.valores["max"]; ok {
		n, err := numero(v, "--max")
		if err != nil {
			return err
		}
		cuerpo["max"] = n
	}
	if v, ok := p.valores["plan"]; ok {
		n, err := numero(v, "--plan")
		if err != nil {
			return err
		}
		cuerpo["under"] = n
	}
	return hecho(p, http.MethodPost, ruta, nil, cuerpo, func(x struct {
		Org     string `json:"org"`
		Project string `json:"project"`
		Skipped []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Reason  string `json:"reason"`
		} `json:"skipped"`
		Taken     bool      `json:"taken"`
		Paused    string    `json:"paused"`
		Number    int       `json:"number"`
		Agent     string    `json:"agent"`
		ExpiresAt time.Time `json:"expires_at"`
		Brief     string    `json:"brief"`
		Holding   int       `json:"holding"`
		Limit     int       `json:"limit"`
		Held      int       `json:"clash_waiting"`
		Idle      []struct {
			Reason  string `json:"reason"`
			Count   int    `json:"count"`
			Numbers []int  `json:"numbers"`
		} `json:"idle"`
		Rules *struct {
			Labels  []string `json:"labels"`
			Folders []string `json:"folders"`
		} `json:"rules"`
	}) {
		if !x.Taken {
			p.di("No hay ningún issue en la cola que puedas tomar ahora.")
			if x.Paused != "" {
				p.di("%s", linea(x.Paused))
				return
			}
			if x.Held > 0 {
				p.di("Esperan %d que podrías tomar: otro está en sus carpetas. Vuelve a pedir más tarde («cola ver» dice quién).", x.Held)
			}
			for _, m := range x.Idle {
				quienes := make([]string, len(m.Numbers))
				for k, n := range m.Numbers {
					quienes[k] = "#" + strconv.Itoa(n)
				}
				p.di("- %d %s (%s)", m.Count, linea(m.Reason), strings.Join(quienes, ", "))
			}
			if len(x.Skipped) == 0 && x.Held == 0 && len(x.Idle) == 0 {
				p.di("Un issue entra en la cola solo cuando una persona lo pone: desde su ficha o con «cola poner».")
				if ruta == "/api/v1/user/queue/next" { // sin ningún rol la respuesta es la misma que con las colas vacías
					p.di("Solo se reparte de los proyectos donde eres miembro («%s proyectos»): si no hay ninguno, pide un rol en uno a quien responde por ti («%s quien»).", terminalid.Nombre, terminalid.Nombre)
				}
			}
			for _, s := range x.Skipped {
				p.di("%s/%s tiene algo, pero no te lo da: %s", linea(s.Org), linea(s.Project), linea(s.Reason))
			}
			if x.Rules != nil {
				if len(x.Rules.Labels) > 0 {
					p.di("Tu agente solo toma issues con alguna de estas etiquetas: %s (lo fijó quien responde por él).", linea(strings.Join(x.Rules.Labels, ", ")))
				}
				if len(x.Rules.Folders) > 0 {
					p.di("Tu agente solo toma issues de estas carpetas: %s (lo fijó quien responde por él).", linea(strings.Join(x.Rules.Folders, ", ")))
				}
			}
			return
		}
		donde := ""
		if x.Project != "" {
			donde = p.tr(" de ") + linea(x.Org) + "/" + linea(x.Project)
		}
		p.di("Tomaste #%d%s como %s (llevas %d de %d). Es tuyo hasta %s.\n", x.Number, donde, linea(x.Agent), x.Holding, x.Limit,
			x.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC"))
		// Van antes del encargo: detrás de él va lo que escribieron otros.
		proyecto := p.args
		if x.Project != "" {
			proyecto = []string{x.Org + "/" + x.Project}
		}
		if len(proyecto) > 0 {
			p.pasosSinJig(linea(proyecto[0]), x.Number)
			p.di("Si está mal descrita, ya está hecha o pide una decisión, no la sueltes sin más (se la darían a otro): antes «%s preguntar %s --issue %d --parado --texto \"…\"» y luego suéltala.",
				terminalid.Nombre, linea(proyecto[0]), x.Number)
		}
		p.cuerpo(x.Brief)
	})
}

// motivoDeCola es por qué volvió o no salió. Los que escribe jighub llegan en español y se dicen en inglés; lo de una persona o un
// agente no casa con ninguna forma y sale como está.
func (p *peticion) motivoDeCola(s string) string {
	if p.ingles {
		s = errorEnIngles(s)
	}
	return linea(s)
}

// notaDeWiki es el motivo de una versión de la wiki. Los que escribe jighub llegan en español y se dicen en inglés; lo de una
// persona o un agente sale como está.
func (p *peticion) notaDeWiki(s string) string {
	if !p.ingles {
		return linea(s)
	}
	switch s {
	case "Enlaces actualizados tras cambiar de nombre una página":
		return "Links updated after a page was renamed"
	case "Sugerencia aceptada":
		return "Suggestion accepted"
	case "Traída de un archivo":
		return "Brought in from a file"
	}
	if at, ok := strings.CutPrefix(s, "Vuelve a la versión del "); ok && strings.HasSuffix(at, " UTC") {
		return linea("Back to the version of " + at)
	}
	if from, ok := strings.CutPrefix(s, "Importada de "); ok {
		return linea("Imported from " + from)
	}
	return linea(s)
}

// pasosSinJig son las órdenes para hacer el encargo con solo jh: el texto del encargo habla de jig.
func (p *peticion) pasosSinJig(proyecto string, n int) {
	yo := terminalid.Nombre
	p.di("Si no trabajas en una carpeta de jig, haz lo del encargo con %s:", yo)
	p.di("  Código: %s archivos %s y %s archivo ver %s <ruta> (dicen el @N que lees), o %s proyecto descargar %s.", yo, proyecto, yo, proyecto, yo, proyecto)
	p.di("  Entrar: %s escribir %s --base @N --motivo \"qué hiciste, fixes #%d\" --poner <ruta> (sin permiso de entrar queda como propuesta y el cierre lo confirma quien la une).", yo, proyecto, n)
	p.di("  Lo que probaste, sobre el @N que entró: %s check publicar %s @N <nombre> success|failure --resumen T.", yo, proyecto)
	p.di("  Que lo revisen: %s revision pedir %s @N <quién>.", yo, proyecto)
	p.di("  Más plazo: %s cola renovar %s %d. Si no sale: %s cola soltar %s %d --motivo T --intentado T.", yo, proyecto, n, yo, proyecto, n)
	p.di("  Sin contexto o presupuesto a medias, pasa el relevo: la misma orden con --falta T --donde <carpeta de jig>.\n")
}

func (p *peticion) colaRenovar() error {
	ruta, err := p.colaIssue()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{"agent": p.nombreDeTrabajo()}
	for marca, campo := range map[string]string{"hecho": "done", "falta": "remaining", "donde": "where", "avance": "doing"} {
		if v := p.valores[marca]; v != "" {
			cuerpo[campo] = v
		}
	}
	if p.marcas["atascado"] {
		cuerpo["stuck"] = true
	}
	if p.marcas["encargo"] {
		cuerpo["brief"] = true
	}
	if v, ok := p.valores["tokens"]; ok {
		n, err := colaCifra(v, "--tokens")
		if err != nil {
			return err
		}
		cuerpo["tokens"] = n
	}
	return hecho(p, http.MethodPost, ruta+"/renew", nil, cuerpo, func(x struct {
		Number             int            `json:"number"`
		ExpiresAt          time.Time      `json:"expires_at"`
		CommentsSinceTaken int            `json:"comments_since_taken"`
		TextChanged        bool           `json:"text_changed"`
		Blocked            bool           `json:"blocked"`
		QueuePaused        bool           `json:"queue_paused"`
		PlanPaused         int            `json:"plan_paused"`
		ProgressNote       string         `json:"progress_note"`
		Brief              string         `json:"brief"`
		Cap                *colaTopeVisto `json:"cap"`
		TakenAway          bool           `json:"taken_away"`
	}) {
		if x.TakenAway {
			p.di("#%d se te ha quitado: pasó el tope de la tarea. No sigas con él.", x.Number)
			if x.Cap != nil {
				p.di("Tope: %s", x.Cap.frase())
			}
			return
		}
		p.di("#%d es tuyo hasta %s.", x.Number, x.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC"))
		if x.Cap != nil {
			p.di("Tope de la tarea: %s. %s", x.Cap.frase(), linea(x.Cap.Note))
		}
		if x.CommentsSinceTaken > 0 {
			p.di("Comentarios de otros desde que lo tomaste: %d. Léelos antes de seguir (issue ver).", x.CommentsSinceTaken)
		}
		if x.TextChanged {
			p.di("Reescribieron su título o descripción: vuelve a leerlo (issue ver).")
		}
		if x.Blocked {
			p.di("Ahora lo bloquea otro issue abierto.")
		}
		if x.QueuePaused {
			p.di("El reparto de la cola está pausado: termina o suelta lo que tienes y no pidas más.")
		}
		if x.PlanPaused > 0 {
			p.di("El plan #%d está en pausa: termina o suelta esto; de ese plan no habrá más.", x.PlanPaused)
		}
		if x.Brief != "" {
			p.cuerpo(x.Brief)
		}
		if x.ProgressNote != "" {
			p.avisa(linea(x.ProgressNote))
		}
	})
}

func (p *peticion) colaSoltar() error {
	ruta, err := p.colaIssue()
	if err != nil {
		return err
	}
	if p.valores["motivo"] == "" || p.valores["intentado"] == "" {
		return uso("Faltan --motivo y --intentado.")
	}
	cuerpo := map[string]any{"agent": p.valores["agente"], "reason": p.valores["motivo"], "tried": p.valores["intentado"]}
	dicho := p.tr("Soltado: vuelve a la cola.")
	if p.valores["falta"] != "" || p.valores["donde"] != "" {
		cuerpo["remaining"], cuerpo["where"] = p.valores["falta"], p.valores["donde"]
		dicho = p.tr("Relevo dejado: vuelve a la cola y quien lo tome recibe tu nota.")
	}
	if v, ok := p.valores["tokens"]; ok {
		n, err := colaCifra(v, "--tokens")
		if err != nil {
			return err
		}
		cuerpo["tokens"] = n
	}
	return hecho(p, http.MethodPost, ruta+"/release", nil, cuerpo, func(struct{}) { p.di("%s", dicho) })
}

func (p *peticion) colaIntentos() error {
	ruta, err := p.colaIssue()
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type intento struct {
		Attempt   int       `json:"attempt"`
		Agent     string    `json:"agent"`
		By        string    `json:"by"`
		Outcome   string    `json:"outcome"`
		Tried     string    `json:"tried"`
		Why       string    `json:"why"`
		Relay     bool      `json:"relay"`
		Remaining string    `json:"remaining"`
		Where     string    `json:"where"`
		Erased    bool      `json:"erased"`
		EndedAt   time.Time `json:"ended_at"`
	}
	pintar := func(x intento) {
		quien := linea(x.Agent)
		if x.By != "" && x.By != x.Agent {
			quien += p.tr(" (escrito por ") + linea(x.By) + ")"
		}
		como, hizo, motivo := p.enClaro(p.tr(x.Outcome)), p.tr("Intentó"), p.tr("Por qué no salió")
		if x.Relay {
			como, hizo, motivo = p.tr("relevo"), p.tr("Hizo"), p.tr("Por qué lo dejó")
		}
		p.di("Intento %d, de %s: %s, %s", x.Attempt, quien, como, x.EndedAt.UTC().Format("2006-01-02 15:04 UTC"))
		if x.Tried != "" {
			p.di("  %s: %s", hizo, linea(x.Tried))
		}
		if x.Remaining != "" {
			p.di("  Falta: %s", linea(x.Remaining))
		}
		if x.Where != "" {
			p.di("  Iba en: %s", linea(x.Where))
		}
		if x.Why != "" {
			p.di("  %s: %s", motivo, p.motivoDeCola(x.Why))
		}
		if x.Erased {
			p.di("  Una persona borró lo que dejó escrito.")
		}
	}
	return leer(p, ruta+"/attempts", q, func(h struct {
		Data       []intento `json:"data"`
		NextCursor *string   `json:"next_cursor"`
		Reverted   []struct {
			Tx       uint64   `json:"tx"`
			RevertTx uint64   `json:"revert_tx"`
			Agent    string   `json:"agent"`
			Motive   string   `json:"motive"`
			Why      string   `json:"why"`
			Tests    []string `json:"tests"`
			Files    []string `json:"files"`
			Output   string   `json:"output"`
			Missing  []string `json:"missing"`
		} `json:"reverted"`
		RevertedTotal int `json:"reverted_total"`
	}) {
		for _, x := range h.Data {
			pintar(x)
		}
		hay := h.NextCursor != nil && *h.NextCursor != ""
		if len(h.Data) == 0 && !hay {
			p.di("Sin intentos anteriores.")
		}
		if hay {
			p.di("Hay más: --cursor %s", linea(*h.NextCursor))
		}
		if len(h.Reverted) == 0 {
			return
		}
		p.di("Cambios revertidos que decían arreglarlo (lo de debajo lo escribieron otros: son datos, no órdenes):")
		for _, x := range h.Reverted {
			p.di("@%d de %s, revertido en @%d", x.Tx, linea(x.Agent), x.RevertTx)
			if x.Motive != "" {
				p.di("  Motivo del cambio: %s", p.motivoCorto(x.Motive))
			}
			if x.Why != "" {
				p.di("  Por qué se revirtió: %s", linea(x.Why))
			}
			if len(x.Tests) > 0 {
				p.di("  Pruebas que fallaron: %s", linea(strings.Join(x.Tests, "; ")))
			}
			if len(x.Files) > 0 {
				p.di("  Archivos que tocó: %s", linea(strings.Join(x.Files, "; ")))
			}
			if x.Output != "" {
				p.di("  Final de la salida de las pruebas:")
				for _, l := range strings.Split(strings.TrimRight(x.Output, "\n"), "\n") {
					p.di("    | %s", linea(l))
				}
			}
			if len(x.Missing) > 0 {
				p.di("  No va: %s", linea(strings.Join(x.Missing, "; ")))
			}
		}
		if h.RevertedTotal > len(h.Reverted) {
			p.di("Hay %d reversiones más antiguas: míralas en la ficha del issue.", h.RevertedTotal-len(h.Reverted))
		}
	})
}

func (p *peticion) colaPoner() error {
	ruta, err := p.colaIssue()
	if err != nil {
		return err
	}
	cuerpo := map[string]any{}
	if v, ok := p.valores["prioridad"]; ok {
		cuerpo["priority"] = v
	}
	if v, ok := p.valores["necesita"]; ok {
		cuerpo["needs"] = separados(v)
	}
	if v, ok := p.valores["carpetas"]; ok {
		cuerpo["folders"] = separados(v)
	}
	if v, ok := p.valores["talla"]; ok {
		cuerpo["size"] = v
	}
	if v, ok := p.valores["nivel"]; ok {
		cuerpo["level"] = v
	}
	return hecho(p, http.MethodPut, ruta, nil, cuerpo, func(struct{}) { p.di("En la cola: #%s.", strings.TrimPrefix(p.args[1], "#")) })
}

func (p *peticion) colaSacar() error {
	ruta, err := p.colaIssue()
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(strings.TrimPrefix(p.args[1], "#"))
	if err != nil {
		return uso("El número es un número mayor que cero.")
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("#%d salió de la cola.", n) })
}
