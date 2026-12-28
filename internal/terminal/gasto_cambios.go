package terminal

// A qué @N fue el gasto que lee `jh gasto importar`, sin adivinar (docs/diseno/TERMINAL.md «Gasto de tokens»). Cuenta para un
// @N lo gastado en una conversación con una tarea de jig abierta: desde `jig start`, o desde el `jig land` anterior, hasta el
// `jig land` que contestó «Entró @N». Y solo si ese @N entró en el proyecto mientras la orden corría: el de otro proyecto no
// pasa. Con dos tareas distintas a la vez, o fuera de una, el gasto va sin @N. Del registro solo se miran esas órdenes y el
// número que contestó land, y nada de ese texto sale de la máquina.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	margenReloj    = 2 * time.Minute // entre el reloj de esta máquina y el del servidor
	paginasCambios = 100             // de 100 cambios: hasta dónde se busca un @N viejo
)

var (
	reOrdenJig = regexp.MustCompile(`(?m)(?:^|[;&|(]|\bdo[ \t]|\bthen[ \t]|\w=\S*[ \t])[ \t]*(?:[^\s;&|"']*/)?jig[ \t]+(start|land|release)\b`)
	reTareaJig = regexp.MustCompile(`jig[ \t]+start[ \t]+(?:--project[ \t]+(\S+)[ \t]+)?("(?:[^"\\]|\\.)*"|'[^']*'|[^\s;&|]+)(?:[ \t]+--project[ \t]+(\S+))?`)
	// jig de antes: «Entró @N (…»; el de salida corta: «Entró @N  motivo», o @N solo sin motivo.
	reEntroJig = regexp.MustCompile(`(?m)^(?:Entró|Landed) @([0-9]{1,10})(?: \(|  |\r?$)`)
)

type bloqueClaude struct {
	Type      string          `json:"type"` // tool_use o tool_result
	ID        string          `json:"id"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Content   json.RawMessage `json:"content"`
}

// tramoClaude es lo que va desde que se abre la tarea, o desde el land anterior, hasta el siguiente land.
type tramoClaude struct {
	semilla      string // el id de la orden que lo abrió: el mismo en las copias de la conversación
	cambio       uint64 // 0: sin @N
	desde, hasta time.Time
	choque       bool // dos @N distintos para el mismo tramo
}

type ordenJigClaude struct {
	verbos []string // en el orden de la orden
	tarea  string
	cuando time.Time
}

// conversacionClaude sigue las órdenes de jig de un registro.
type conversacionClaude struct {
	tramos  map[string]*tramoClaude // los de todos los registros, por semilla
	ordenes map[string]ordenJigClaude
	tarea   string // la tarea abierta; vacía, ninguna
	dudosa  bool   // dos tareas distintas a la vez: nada lleva @N hasta soltar
	tramo   *tramoClaude
}

func (c *conversacionClaude) abrir(semilla string) {
	t := c.tramos[semilla]
	if t == nil {
		t = &tramoClaude{semilla: semilla}
		c.tramos[semilla] = t
	}
	c.tramo = t
}

// leer mira las órdenes pedidas y contestadas en el contenido de un mensaje.
func (c *conversacionClaude) leer(contenido json.RawMessage, cuando time.Time) {
	var bloques []bloqueClaude
	if json.Unmarshal(contenido, &bloques) != nil {
		return // un mensaje de texto suelto
	}
	for _, b := range bloques {
		switch b.Type {
		case "tool_use":
			c.pedida(b, cuando)
		case "tool_result":
			c.contestada(b, cuando)
		}
	}
}

func (c *conversacionClaude) pedida(b bloqueClaude, cuando time.Time) {
	var entrada struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(b.Input, &entrada) != nil {
		return
	}
	o := ordenJigClaude{cuando: cuando}
	for _, m := range reOrdenJig.FindAllStringSubmatchIndex(entrada.Command, -1) {
		verbo := entrada.Command[m[2]:m[3]]
		o.verbos = append(o.verbos, verbo)
		if verbo == "start" {
			o.tarea = "?"
			if t := reTareaJig.FindStringSubmatch(entrada.Command[m[0]:]); t != nil {
				o.tarea = t[2] + "\x00" + t[1] + t[3]
			}
		}
	}
	if len(o.verbos) > 0 {
		c.ordenes[b.ID] = o
	}
}

func (c *conversacionClaude) contestada(b bloqueClaude, cuando time.Time) {
	o, ok := c.ordenes[b.ToolUseID]
	if !ok {
		return
	}
	delete(c.ordenes, b.ToolUseID)
	for _, verbo := range o.verbos {
		switch verbo {
		case "start":
			switch {
			case b.IsError:
			case c.tarea == "":
				c.tarea, c.dudosa = o.tarea, false
				c.abrir(b.ToolUseID)
			case c.tarea != o.tarea:
				c.dudosa, c.tramo = true, nil
			}
		case "land":
			entraron := map[string]bool{}
			for _, m := range reEntroJig.FindAllStringSubmatch(textoDeResultado(b.Content), -1) {
				entraron[m[1]] = true
			}
			if len(entraron) == 0 || c.tramo == nil || c.dudosa {
				continue // no entró (un choque: la tarea sigue) o no se sabe de qué era
			}
			if len(entraron) == 1 {
				for s := range entraron {
					n, err := strconv.ParseUint(s, 10, 64)
					if err != nil || n == 0 {
						continue
					}
					if c.tramo.cambio != 0 && c.tramo.cambio != n {
						c.tramo.choque = true
					}
					c.tramo.cambio, c.tramo.desde, c.tramo.hasta = n, o.cuando, cuando
				}
			}
			c.abrir(b.ToolUseID)
		case "release":
			c.tarea, c.dudosa, c.tramo = "", false, nil
		}
	}
}

// textoDeResultado es lo que contestó una orden, venga como texto o en bloques.
func textoDeResultado(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var bloques []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &bloques) != nil {
		return ""
	}
	partes := make([]string, len(bloques))
	for i, b := range bloques {
		partes[i] = b.Text
	}
	return strings.Join(partes, "\n")
}

// confirmarCambios deja el @N solo en los tramos cuyo cambio entró en ese proyecto mientras corría su `jig land`, leyendo la
// lista de cambios (ruta) hasta el más viejo que haga falta. Devuelve cuántos tramos decían un @N que no coincide. Con error,
// ninguno queda con @N. Sin @N que comprobar no llama al servidor.
func (p *peticion) confirmarCambios(ruta string, entradas []gastoEntrada) (int, error) {
	tramos := map[*tramoClaude]bool{}
	var masViejo uint64
	for _, e := range entradas {
		t := e.tramo
		if t == nil || t.cambio == 0 {
			continue
		}
		if t.choque {
			t.cambio = 0
			continue
		}
		tramos[t] = true
		if masViejo == 0 || t.cambio < masViejo {
			masViejo = t.cambio
		}
	}
	if len(tramos) == 0 {
		return 0, nil
	}
	entrados := map[uint64]time.Time{}
	q := url.Values{"limit": {"100"}}
	for range paginasCambios {
		var pagina struct {
			Data []struct {
				Tx        uint64     `json:"tx"`
				Kind      string     `json:"kind"`
				CreatedAt *time.Time `json:"created_at"`
			} `json:"data"`
			Next *string `json:"next_cursor"`
		}
		datos, err := p.api(http.MethodGet, ruta, q, nil)
		if err == nil {
			err = json.Unmarshal(datos, &pagina)
		}
		if err != nil {
			for t := range tramos {
				t.cambio = 0
			}
			return 0, err
		}
		for _, x := range pagina.Data {
			if x.Kind == "land" && x.CreatedAt != nil {
				entrados[x.Tx] = *x.CreatedAt
			}
		}
		if pagina.Next == nil || *pagina.Next == "" || len(pagina.Data) == 0 || pagina.Data[len(pagina.Data)-1].Tx <= masViejo {
			break
		}
		q.Set("cursor", *pagina.Next)
	}
	fuera := 0
	for t := range tramos {
		cuando, ok := entrados[t.cambio]
		if !ok || cuando.Before(t.desde.Add(-margenReloj)) || cuando.After(t.hasta.Add(margenReloj)) {
			t.cambio = 0
			fuera++
		}
	}
	return fuera, nil
}
