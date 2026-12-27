// Package declarado dice en palabras, para jh y el MCP, lo que declara el jig de origen de un cambio subido con jig
// (`declared_origin` y `omitted` de la API). Nada de ello se comprobó en este servidor, y es texto ajeno: quien lo escribe lo
// marca.
package declarado

import (
	"slices"
	"strconv"
)

// Aviso es lo que se dice de todo lo declarado; Marca, lo que va en la línea de un listado.
const (
	Aviso = "declarado por el origen, no comprobado aquí" // idioma: no
	Marca = " [declarado, no comprobado aquí]"            // idioma: no
)

const (
	tope      = 500 // runas de cada orden
	topeZonas = 20
)

// Origen es `declared_origin`.
type Origen struct {
	Check     *Orden  `json:"check"`
	Zones     []Orden `json:"zones"`
	AgentTest *bool   `json:"agent_test"`
	Green     string  `json:"green"`
}

// Orden es una comprobación que el origen dice haber corrido.
type Orden struct {
	Command    string `json:"command"`
	DurationMs uint64 `json:"duration_ms"`
}

// Campos es lo que la API da de un cambio subido con jig junto a sus campos de siempre; va incrustado en lo que se lee de ella.
type Campos struct {
	Origen      *Origen  `json:"declared_origin"` // nil: el cambio no es declarado
	Omitted     []string `json:"omitted"`
	Unpublished bool     `json:"unpublished"` // llegó sin archivos publicados
	// Estado es `state`, para lo que lo trae aunque jig no contestara y falte Origen.
	Estado string `json:"state"`
}

// Marcas va en la línea de un listado; vacío si el cambio no es declarado.
func (c Campos) Marcas() string {
	if !c.declarado() {
		return ""
	}
	s := Marca
	for _, f := range c.Faltan() {
		s += " [" + f + "]"
	}
	return s
}

func (c Campos) declarado() bool { return c.Origen != nil || c.Estado == "declared" }

// Faltan dice qué no publicó el origen.
func (c Campos) Faltan() []string {
	if !c.declarado() {
		return nil
	}
	var out []string
	if c.Unpublished {
		out = append(out, "sin archivos publicados") // idioma: no
	} else if slices.Contains(c.Omitted, "files") {
		out = append(out, "faltan versiones de archivos") // idioma: no
	}
	for _, x := range [][2]string{{"agent", "agente no publicado"}, {"model", "modelo no publicado"}, {"reason", "motivo no publicado"}, // idioma: no
		{"task", "tarea no publicada"}, {"notes", "nota no publicada"}, {"check", "comprobación no publicada"}, // idioma: no
		{"zones", "zonas no publicadas"}} { // idioma: no
		if slices.Contains(c.Omitted, x[0]) {
			out = append(out, x[1])
		}
	}
	return out
}

// Datos son las comprobaciones que declara el origen, una por línea y con tope.
func (c Campos) Datos() []string {
	o := c.Origen
	if o == nil {
		return nil
	}
	var out []string
	if o.Check != nil {
		out = append(out, "comprobación: "+o.Check.texto()) // idioma: no
	}
	for _, z := range o.Zones[:min(len(o.Zones), topeZonas)] {
		out = append(out, "zona: "+z.texto())
	}
	if mas := len(o.Zones) - topeZonas; mas > 0 {
		out = append(out, "zonas: y "+strconv.Itoa(mas)+" más") // idioma: no
	}
	prueba := "no dicho" // idioma: no
	if o.AgentTest != nil {
		prueba = "no (falló)" // idioma: no
		if *o.AgentTest {
			prueba = "sí (pasó)" // idioma: no
		}
	}
	verde := "no dicho" // idioma: no
	switch o.Green {
	case "fast":
		verde = "rápido" // idioma: no
	case "full":
		verde = "completo"
	}
	return append(out, "prueba del agente: "+prueba, "verde en el origen: "+verde) // idioma: no
}

func (o Orden) texto() string {
	v := []rune(o.Command)
	if len(v) > tope {
		v = append(v[:tope], '…')
	}
	return string(v) + " (" + strconv.FormatUint(o.DurationMs, 10) + " ms)"
}
