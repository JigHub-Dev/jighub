package terminal

// La pantalla de «jh enjambre <org/proyecto>»: el tronco y desde cuándo, lo atascado (con las alertas), lo que espera a una
// persona, quién trabaja en qué, la cola de tareas y las órdenes de una persona. Sale de tres lecturas de /api/v1: swarm,
// verification y queue. Con --seguir aguarda en el servidor a que pase algo (events?wait) y la repite si cambió.

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/terminalid"
)

// maxFilasCola es cuántas tareas se escriben de cada grupo de la cola: la lista entera está en «cola ver».
const maxFilasCola = 5

type vistaEnjambre struct {
	Tip          uint64            `json:"tip"`
	Status       string            `json:"status"`
	Agents       int               `json:"agents_working"`
	Stuck        []cosaEnjambre    `json:"stuck"`
	NeedsPerson  []cosaEnjambre    `json:"needs_person"`
	Folders      []carpetaEnjambre `json:"folders"`
	Said         []avanceDicho     `json:"said"` // agentes sin carpeta ocupada
	Intents      []avisoRuta       `json:"intents"`
	Incomplete   []string          `json:"incomplete"`
	Forecast     *previsionDicha   `json:"forecast"`
	Halted       bool              `json:"halted"`
	HaltReason   string            `json:"halt_reason"`
	Verification fechasDelTronco   `json:"verification"`
	Queue        *pagina[colaFila] `json:"queue"` // nil: quien mira no la ve
}

type carpetaEnjambre struct {
	Agent    string    `json:"agent"`
	State    string    `json:"state"`
	Task     string    `json:"task"`
	Subtask  string    `json:"subtask"`
	Since    time.Time `json:"since"`
	Stalled  bool      `json:"stalled"`
	NoSignal bool      `json:"no_signal"`
	// Paths son los archivos sin entrar; Draft, cuántos hay, que pueden ser más.
	Paths []string `json:"paths"`
	Draft int      `json:"draft_files"`
	// Said: lo que su agente dice de sí.
	Said *avanceDicho `json:"said"`
}

// maxRutasCarpeta es cuántos archivos sin entrar se nombran de cada carpeta.
const maxRutasCarpeta = 6

// rutasDeCarpeta nombra los primeros; vacío si la carpeta no dice ninguno.
func rutasDeCarpeta(paths []string, total int) string {
	if len(paths) == 0 {
		return ""
	}
	vistos := paths[:min(len(paths), maxRutasCarpeta)]
	s := "toca: " + linea(strings.Join(vistos, ", "))
	if mas := max(total, len(paths)) - len(vistos); mas > 0 {
		s += " (y " + strconv.Itoa(mas) + " más)"
	}
	return s
}

// fechasDelTronco es lo que la verificación dice de cuándo.
type fechasDelTronco struct {
	Unverified int `json:"unverified"`
	Green      *struct {
		Tx uint64    `json:"tx"`
		At time.Time `json:"at"`
	} `json:"green"`
	Incident *struct {
		OpenedAt  time.Time `json:"opened_at"`
		LastGreen uint64    `json:"last_green"`
	} `json:"incident"`
}

// fraseDelTronco dice si está verde o rojo y desde cuándo. De un verde solo se sabe cuándo se comprobó.
func fraseDelTronco(estado string, v fechasDelTronco) string {
	switch {
	case estado == "red" && v.Incident != nil:
		s := strings.TrimSpace("rojo " + desde(v.Incident.OpenedAt))
		if v.Incident.LastGreen > 0 {
			s += " (último verde @" + n10(v.Incident.LastGreen) + ")"
		}
		return s
	case estado == "green" && v.Green != nil:
		return "verde (" + strings.TrimSpace("comprobado @"+n10(v.Green.Tx)+" "+fecha(v.Green.At)) + ")"
	case estado == "unverified" && v.Green != nil:
		ultimo := strings.TrimSpace("último verde @" + n10(v.Green.Tx) + " " + fecha(v.Green.At))
		return "sin verificar (" + strconv.Itoa(v.Unverified) + " sin probar; " + ultimo + ")"
	}
	return estadoEs(estado)
}

func (p *peticion) enjambre() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if p.marcas["seguir"] {
		return p.seguirEnjambre(base)
	}
	if _, hay := p.valores["max"]; hay {
		return uso("--max va con --seguir.")
	}
	x, datos, err := p.leerEnjambre(base)
	if err != nil {
		return err
	}
	if p.json() {
		if err := escribeJSON(p.e.Salida, p.ocultos, datos); err != nil {
			return fallo(salidaServidor, err.Error())
		}
		return nil
	}
	p.pintarEnjambre(x)
	return nil
}

// leerEnjambre hace las tres lecturas. datos es lo que sale con --json: la respuesta de swarm con «verification» y, si quien
// mira la ve, «queue» entera.
func (p *peticion) leerEnjambre(base string) (vistaEnjambre, []byte, error) {
	var x vistaEnjambre
	datos, err := p.api(http.MethodGet, base+"/swarm", nil, nil)
	if err != nil {
		return x, nil, err
	}
	var junto map[string]json.RawMessage
	if json.Unmarshal(datos, &junto) != nil || junto == nil {
		return x, nil, noSeEntiende()
	}
	if junto["verification"], err = p.api(http.MethodGet, base+"/verification", nil, nil); err != nil {
		return x, nil, err
	}
	_, cola, err := enteras[json.RawMessage](p, base+"/queue")
	var f *falla
	switch {
	case err == nil:
		junto["queue"] = cola
	case errors.As(err, &f) && (f.salida == salidaPermiso || f.salida == salidaNoExiste): // no es de quien mira
	default:
		return x, nil, err
	}
	if datos, err = json.Marshal(junto); err != nil || json.Unmarshal(datos, &x) != nil {
		return x, nil, noSeEntiende()
	}
	return x, datos, nil
}

func (p *peticion) pintarEnjambre(x vistaEnjambre) {
	proyecto := linea(p.args[0])
	p.di("%s  @%d, %s. Agentes trabajando: %d.", proyecto, x.Tip, fraseDelTronco(x.Status, x.Verification), x.Agents)
	if x.Halted {
		p.di("%s", partes(p.tr("Enjambre parado: los agentes no entran cambios ni toman tareas"), linea(x.HaltReason)))
	}
	lista := func(titulo string, cosas []cosaEnjambre) {
		if len(cosas) == 0 {
			return
		}
		p.di("\n%s (%d)", titulo, len(cosas))
		for _, c := range cosas {
			p.di("  %s", partes(linea(c.Label), linea(c.ID), arroba(c.Agent), desde(c.Since)))
			p.di("    %s", linea(c.Title))
			if c.URL != "" {
				p.di("    %s", linea(c.URL))
			}
			if s := siguientePaso(c.Kind, p.args[0], c.ID, c.Agent); s != "" {
				p.di("    > %s", s)
			}
		}
	}
	lista("Atascado", x.Stuck)
	lista(p.tr("Espera a una persona"), x.NeedsPerson)
	var ocupadas []carpetaEnjambre
	for _, f := range x.Folders {
		if f.State == "busy" {
			ocupadas = append(ocupadas, f)
		}
	}
	if len(ocupadas) > 0 {
		p.di("\nTrabajando (%d)", len(ocupadas))
	}
	for _, f := range ocupadas {
		tarea := f.Subtask
		if tarea == "" {
			tarea = f.Task
		}
		marca := ""
		switch {
		case f.NoSignal:
			marca = p.tr("sin latido")
		case f.Stalled:
			marca = "parado"
		}
		p.di("  %s", partes(arroba(f.Agent), linea(tarea), desde(f.Since), marca))
		if rutas := rutasDeCarpeta(f.Paths, f.Draft); rutas != "" {
			p.di("    %s", rutas)
		}
		if f.Said != nil {
			p.di("    %s", f.Said.frase())
		}
	}
	if len(x.Said) > 0 {
		p.di("\nSin carpeta, dicen en qué van (%d)", len(x.Said))
		for _, a := range x.Said {
			p.di("  %s", partes(arroba(a.Agent), a.frase(), desde(a.At)))
		}
	}
	if len(x.Intents) > 0 {
		p.di("\nAvisaron que van a tocar (%d; no bloquea)", len(x.Intents))
		for _, a := range x.Intents {
			p.di("  %s", a.enLinea())
		}
	}
	p.pintarPrevision(x.Forecast, "")
	switch {
	case len(x.Incomplete) > 0:
		p.di("\nNo se pudo leer %s: puede faltar algo.", linea(strings.Join(x.Incomplete, ", ")))
	case len(x.Folders) == 0 && x.Agents > 0:
		p.di("\nEl detalle es de los miembros del proyecto.")
	case len(x.Stuck)+len(x.NeedsPerson) == 0:
		p.di("\nNada atascado ni esperando a una persona.")
	}
	if x.Queue != nil {
		p.pintarColaDeTareas(x.Queue.Data)
		p.pintarOrdenesDePersona(x.Halted)
	}
}

// pintarColaDeTareas cuenta la cola por lo que le pasa a cada tarea y enseña las que no están libres.
func (p *peticion) pintarColaDeTareas(cola []colaFila) {
	if len(cola) == 0 {
		p.di("\nCola de tareas: vacía.")
		return
	}
	var tomadas, espera, sinAgente, choque []string
	libres := 0
	for _, t := range cola {
		fila := func(detalle string) string {
			return partes("#"+strconv.Itoa(t.Number), detalle, linea(t.Title))
		}
		switch {
		case t.Agent != "":
			tomadas = append(tomadas, fila(strings.TrimSpace(arroba(t.Agent)+" hasta "+fecha(t.ExpiresAt))))
		case t.Unmatched:
			sinAgente = append(sinAgente, fila(linea(t.Waiting)))
		case t.Deferred:
			porque := t.Waiting
			if porque == "" {
				quien := make([]string, len(t.Clashes))
				for k, c := range t.Clashes {
					quien[k] = c.frase()
				}
				porque = strings.Join(quien, "; ")
			}
			choque = append(choque, fila(linea(porque)))
		case t.Waiting != "":
			espera = append(espera, fila(linea(t.Waiting)))
		default:
			libres++
		}
	}
	p.di("\nCola de tareas: %s, %s, %d en espera, %d sin agente, %d por choque.",
		contadas(len(tomadas), "tomada", "tomadas"), contadas(libres, "libre", "libres"), len(espera), len(sinAgente), len(choque))
	grupo := func(titulo string, filas []string) {
		if len(filas) == 0 {
			return
		}
		p.di("  %s", titulo)
		for _, f := range filas[:min(len(filas), maxFilasCola)] {
			p.di("    %s", f)
		}
		if mas := len(filas) - maxFilasCola; mas > 0 {
			p.di("    y %d más: %s cola ver %s", mas, terminalid.Nombre, linea(p.args[0]))
		}
	}
	grupo("Tomadas", tomadas)
	grupo(p.tr("En espera"), espera)
	grupo(p.tr("Sin agente que pueda"), sinAgente)
	grupo(p.tr("Por choque"), choque)
}

// pintarOrdenesDePersona son las órdenes para actuar que no van pegadas a una cosa de las listas. Las preguntas se contestan
// solo en la web: la dirección va con cada una.
func (p *peticion) pintarOrdenesDePersona(parado bool) {
	proyecto := p.args[0]
	if !argSeguro.MatchString(proyecto) {
		return
	}
	p.di("\nÓrdenes de una persona")
	if parado {
		p.di("  El enjambre lo reanuda una persona en la web, en la pantalla Enjambre.")
	} else {
		p.di("  %s enjambre parar %s [--motivo T]   (pide los ajustes del proyecto)", terminalid.Nombre, proyecto)
	}
	p.di("  %s agente pausar <agente> [--motivo T]   (uno tuyo)", terminalid.Nombre)
	p.di("  %s cola poner %s <número>   (encolar un issue)", terminalid.Nombre, proyecto)
}

// avanzarEventos pide lo que pasó en el proyecto desde el cursor de q y lo adelanta.
func (p *peticion) avanzarEventos(base string, q url.Values) error {
	datos, err := p.api(http.MethodGet, base+"/events", q, nil)
	if err != nil {
		return err
	}
	var pg pagina[json.RawMessage]
	if json.Unmarshal(datos, &pg) != nil || pg.NextCursor == nil || *pg.NextCursor == "" {
		return noSeEntiende()
	}
	q.Del("start")
	q.Set("cursor", *pg.NextCursor)
	return nil
}

// textoEnjambre es la pantalla como texto, para saber si cambió lo que se ve.
func (p *peticion) textoEnjambre(x vistaEnjambre) string {
	var b strings.Builder
	fuera := p.out
	p.out = &b
	p.pintarEnjambre(x)
	p.out = fuera
	return b.String()
}

// seguirEnjambre escribe la pantalla y la repite cuando cambia, hasta Ctrl-C o --max. Entre una lectura y otra aguarda en el
// servidor; lo que no deja un evento (un latido que falta) se ve al vencer esa espera.
func (p *peticion) seguirEnjambre(base string) error {
	var hasta time.Time
	if v, hay := p.valores["max"]; hay {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 || d > maxEspera {
			return uso("--max es un tiempo como 90s, 30m o 2h, de 24h como mucho.")
		}
		hasta = p.e.Ahora().Add(d)
	}
	// corto es d sin pasarse de --max.
	corto := func(d time.Duration) time.Duration {
		if hasta.IsZero() {
			return d
		}
		return max(0, min(d, hasta.Sub(p.e.Ahora())))
	}
	q := url.Values{"start": {"now"}}
	escrito := ""
	vuelta := func() error {
		// El cursor se toma antes de la primera lectura: lo que pase entre medias no se pierde.
		if q.Get("cursor") == "" {
			if err := p.avanzarEventos(base, q); err != nil {
				return err
			}
		}
		leido := p.e.Ahora()
		x, datos, err := p.leerEnjambre(base)
		if err != nil {
			return err
		}
		// La previsión cambia con el reloj: no cuenta para saber si cambió la pantalla, pero se escribe con ella.
		sinPrevision := x
		sinPrevision.Forecast = nil
		if clave := p.textoEnjambre(sinPrevision); clave != escrito {
			switch {
			case p.json():
				if err := escribeJSON(p.e.Salida, p.ocultos, datos); err != nil {
					return fallo(salidaServidor, err.Error())
				}
			default:
				if escrito != "" {
					p.di("\n---- %s ----", fecha(p.e.Ahora()))
				}
				_, _ = io.WriteString(p.out, p.textoEnjambre(x))
			}
			escrito = clave
		}
		espera := corto(esperaEventos)
		if espera <= 0 {
			return nil
		}
		q.Set("wait", strconv.Itoa(int((espera+time.Second-1)/time.Second)))
		if err := p.avanzarEventos(base, q); err != nil {
			return err
		}
		// Con mucho movimiento, o un servidor que contesta sin aguardar, no se lee sin pausa.
		if pausa := corto(pausaEventos - p.e.Ahora().Sub(leido)); pausa > 0 {
			return p.e.Dormir(p.ctx, pausa)
		}
		return nil
	}
	fallos := 0
	for p.ctx.Err() == nil && (hasta.IsZero() || p.e.Ahora().Before(hasta)) {
		err := vuelta()
		if err == nil {
			fallos = 0
			continue
		}
		if p.ctx.Err() != nil {
			break
		}
		var f *falla
		if fallos++; !errors.As(err, &f) || f.salida != salidaServidor || fallos >= fallosSeguidos {
			return err
		}
		if p.e.Dormir(p.ctx, corto(max(pasoEspera, time.Duration(f.espera)*time.Second))) != nil {
			break
		}
	}
	return nil
}
