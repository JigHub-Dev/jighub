// Package espera es lo que comparten «jh esperar» y wait_for en lo que mira un enjambre (el verde del tronco, un cambio
// retenido, la cola y un plan): qué cuenta como cumplido, como imposible o como pendiente, y el cursor con que se sigue sin
// perder nada entre una llamada y la siguiente. No lee nada: quien llama pide cada cosa a la API, con sus permisos.
package espera

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/enclaro"
)

// Resultado es en qué quedó un vistazo: cumplido (Hecho), imposible o, sin ninguno de los dos, pendiente de Falta. Ajeno es lo
// que escribieron otros y va aparte: cada frente lo limpia antes de enseñarlo. Lo demás es texto de jighub.
type Resultado struct {
	Hecho     string
	Imposible string
	Falta     string
	Ajeno     string
	Cursor    string // para seguir sin perder nada (la cola y un plan)
	Motivo    string // por qué acabó (motivos.go); vacío mientras sigue pendiente
}

// Marca es el verde del verificador.
type Marca struct {
	Tx uint64 `json:"tx"`
}

// Verificacion es lo que se mira de GET …/verification.
type Verificacion struct {
	Enabled   bool   `json:"enabled"`
	Status    string `json:"status"`
	Green     *Marca `json:"green"`
	GreenFull *Marca `json:"green_full"`
	Incident  *struct {
		Suspects []uint64 `json:"suspects"`
		Tests    []string `json:"tests"`
	} `json:"incident"`
	Reverts []struct {
		Tx       uint64 `json:"tx"`
		RevertTx uint64 `json:"revert_tx"`
		Summary  string `json:"summary"`
	} `json:"reverts"`
	// Held son las sospechas que el verificador no revierte solo.
	Held []struct {
		Tx       uint64 `json:"tx"`
		StillRed bool   `json:"still_red"`
		// Solo en lo revertido que volvió en parte.
		RevertedBy uint64 `json:"reverted_by"`
		BackBy     uint64 `json:"back_by"`
	} `json:"held"`
	// Untested es por qué nadie está probando lo que entra; nil si alguien lo hace.
	Untested *struct {
		Reason string `json:"reason"`
	} `json:"untested"`
}

// Verde mira si el verificador dio por bueno @n (con completo, con la batería entera) o, con n 0, si el tronco no está en rojo.
func Verde(v Verificacion, n uint64, completo bool) Resultado {
	verde := v.Green
	if completo {
		verde = v.GreenFull
	}
	hasta := ""
	if verde != nil {
		hasta = fmt.Sprintf(" (verde hasta @%d)", verde.Tx)
	}
	if n != 0 {
		for _, r := range v.Reverts {
			if r.Tx == n {
				que := fmt.Sprintf("se revirtió en @%d", r.RevertTx) // idioma: no
				for _, h := range v.Held {
					if h.Tx == n && h.RevertedBy != 0 {
						que = enclaro.Volvio(h.RevertedBy, h.BackBy, nil, nil)
					}
				}
				return Resultado{Imposible: fmt.Sprintf("@%d %s.", n, que), Ajeno: r.Summary, Motivo: MotivoRevertido}
			}
		}
	}
	if !v.Enabled {
		return Resultado{Imposible: "este proyecto no tiene verificador: no hay verde que esperar.", Motivo: MotivoSinVerificador} // idioma: no
	}
	var pruebas string
	if v.Incident != nil {
		pruebas = strings.Join(v.Incident.Tests, ", ")
	}
	if n == 0 {
		if v.Incident == nil && v.Status != "red" {
			return Resultado{Hecho: "el tronco no está en rojo" + hasta + ".", Motivo: MotivoVerde} // idioma: no
		}
		return Resultado{Falta: "que el tronco vuelva a verde", Ajeno: pruebas} // idioma: no
	}
	if verde != nil && verde.Tx >= n {
		return Resultado{Hecho: fmt.Sprintf("el verificador dio por bueno @%d%s.", n, hasta), Motivo: MotivoVerde} // idioma: no
	}
	for _, h := range v.Held {
		if h.Tx == n && h.StillRed { // corrió y falló: sin decirlo se espera un verde que no llega solo
			return Resultado{Falta: fmt.Sprintf("que alguien lo decida: @%d falló las pruebas y el servidor no lo revierte solo (revertirlo o arreglarlo)", n)} // idioma: no
		}
	}
	if v.Incident != nil && slices.Contains(v.Incident.Suspects, n) {
		return Resultado{Falta: fmt.Sprintf("que se aclare el rojo: @%d está entre los sospechosos", n), Ajeno: pruebas} // idioma: no
	}
	falta := fmt.Sprintf("que el verificador llegue a @%d", n) // idioma: no
	if u := v.Untested; u != nil {                             // sin decirlo se espera sin saber que hace falta una máquina
		if u.Reason == "no_matching_runner" {
			falta += " (ahora nadie puede probarlo: ningún runner conectado sirve para este proyecto)" // idioma: no
		} else {
			falta += " (ahora nadie puede probarlo: no hay ningún runner conectado)" // idioma: no
		}
	}
	return Resultado{Falta: falta}
}

// Retencion es lo que se mira de cada cambio retenido (GET …/approvals).
type Retencion struct {
	ID       string  `json:"id"`
	State    string  `json:"state"`
	Motive   string  `json:"motive"`
	Tx       *uint64 `json:"tx"`
	Decision *struct {
		Reason string `json:"reason"`
	} `json:"decision"`
}

// Retenido mira si ya decidieron el cambio retenido id. La lista es la de un solo tronco: cada uno numera los suyos.
func Retenido(lista []Retencion, id string) Resultado {
	i := slices.IndexFunc(lista, func(x Retencion) bool { return x.ID == id })
	if i < 0 {
		return Resultado{Imposible: "no hay un cambio retenido con ese id en ese tronco.", Motivo: MotivoNoExiste} // idioma: no
	}
	x := lista[i]
	motivo := ""
	if x.Decision != nil {
		motivo = x.Decision.Reason
	}
	switch x.State {
	case "pending":
		return Resultado{Falta: "que una persona lo apruebe o lo rechace"} // idioma: no
	case "approved":
		return Resultado{Falta: "que entre en el tronco: ya está aprobado"} // idioma: no
	case "landed":
		if x.Tx == nil {
			return Resultado{Hecho: "lo aprobaron y ya entró.", Motivo: MotivoEntro} // idioma: no
		}
		return Resultado{Hecho: fmt.Sprintf("lo aprobaron y entró como @%d.", *x.Tx), Motivo: MotivoEntro} // idioma: no
	case "rejected":
		return Resultado{Imposible: "lo rechazaron o lo retiraron: no va a entrar.", Ajeno: motivo, Motivo: MotivoRechazado} // idioma: no
	case "blocked":
		return Resultado{Imposible: "lo aprobaron, pero no pudo entrar: míralo antes de volver a entrarlo.", Ajeno: motivo, Motivo: MotivoBloqueada} // idioma: no
	}
	return Resultado{Imposible: "se cerró sin entrar.", Motivo: MotivoSinEntrar} // idioma: no
}

// ErrCursor es un cursor que no dio ninguna espera de esta clase.
var ErrCursor = errors.New("el cursor es el que devolvió la llamada anterior, tal cual") // idioma: no

// El cursor es «q:3.7» (la cola) o «t:12h.15f» (las tareas de un plan): lo que ya se vio, por número y con su letra.
const (
	cursorCola = "q:"
	cursorPlan = "t:"
	cursorMax  = 8 << 10
)

// marcas son los números ya vistos y en qué estaban (0 en la cola).
type marcas map[int]byte

// leer da nil si no hay cursor: se empieza a mirar ahora.
func leer(prefijo, s string) (marcas, error) {
	if s == "" {
		return nil, nil
	}
	resto, ok := strings.CutPrefix(s, prefijo)
	if !ok || len(s) > cursorMax {
		return nil, ErrCursor
	}
	out := marcas{}
	if resto == "" {
		return out, nil
	}
	for _, x := range strings.Split(resto, ".") {
		var letra byte
		if i := len(x) - 1; i >= 0 && strings.IndexByte("hdf", x[i]) >= 0 {
			letra, x = x[i], x[:i]
		}
		n, err := strconv.Atoi(x)
		if err != nil || n <= 0 {
			return nil, ErrCursor
		}
		out[n] = letra
	}
	return out, nil
}

func (m marcas) cursor(prefijo string) string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(m)) {
		x := strconv.Itoa(n)
		if m[n] != 0 {
			x += string(m[n])
		}
		out = append(out, x)
	}
	return prefijo + strings.Join(out, ".")
}

// nuevas son los números de ahora que antes no estaban así, de menor a mayor.
func nuevas(antes, ahora marcas) []int {
	var out []int
	for n, letra := range ahora {
		if era, visto := antes[n]; !visto || era != letra {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// comunes es lo de ahora que ya se había visto: lo que se fue se olvida, para que cuente otra vez si vuelve.
func comunes(antes, ahora marcas) marcas {
	out := marcas{}
	for n, letra := range ahora {
		if era, visto := antes[n]; visto && era == letra {
			out[n] = letra
		}
	}
	return out
}

// EnCola es lo que se mira de cada issue de la cola (GET …/queue).
type EnCola struct {
	Number   int      `json:"number"`
	Title    string   `json:"title"`
	Priority string   `json:"priority"`
	Needs    []string `json:"needs"`
	Agent    string   `json:"agent"`
	Waiting  string   `json:"waiting"`
}

// RepartoPausado es como empieza el «waiting» de lo libre en una cola con el reparto pausado (internal/issues).
const RepartoPausado = "reparto pausado"

// Cola se cumple cuando hay una tarea libre que se reparte y que no estaba en desde. Sin desde vale cualquiera: quien no pudo
// tomar ninguna de las que se le dijeron sigue con el cursor y no vuelve a oír de ellas. libres son las que cuentan ahora.
func Cola(desde string, cola []EnCola) (r Resultado, libres []EnCola, err error) {
	antes, err := leer(cursorCola, desde)
	if err != nil {
		return Resultado{}, nil, err
	}
	ahora := marcas{}
	for _, x := range cola {
		if x.Agent == "" && x.Waiting == "" {
			ahora[x.Number] = 0
		}
	}
	news := nuevas(antes, ahora)
	if len(news) == 0 {
		falta := "que haya una tarea libre en la cola" // idioma: no
		if slices.ContainsFunc(cola, func(x EnCola) bool { return strings.HasPrefix(x.Waiting, RepartoPausado) }) {
			falta = "que una persona reanude el reparto: está pausado" // idioma: no
		}
		return Resultado{Falta: falta, Cursor: ahora.cursor(cursorCola)}, nil, nil
	}
	for _, x := range cola {
		if _, ok := slices.BinarySearch(news, x.Number); ok {
			libres = append(libres, x)
		}
	}
	return Resultado{Hecho: fmt.Sprintf("hay %d en la cola sin tomar.", len(libres)), Cursor: ahora.cursor(cursorCola), Motivo: MotivoTareaLibre}, libres, nil // idioma: no
}

// Plan es lo que se mira de GET …/issues/{number}/plan.
type Plan struct {
	Number     int `json:"number"`
	Total      int `json:"total"`
	Done       int `json:"done"`
	Discarded  int `json:"discarded"`
	InProgress int `json:"in_progress"`
	Failed     int `json:"failed"`
	Pending    int `json:"pending"`
	Tasks      []struct {
		Number int    `json:"number"`
		State  string `json:"state"`
	} `json:"tasks"`
}

// letraDe es la marca de una tarea que ya no se mueve sola; 0 mientras sí.
func letraDe(state string) byte {
	switch state {
	case "done":
		return 'h'
	case "discarded":
		return 'd'
	case "failed":
		return 'f'
	}
	return 0
}

var nombreDeLetra = map[byte]string{'h': "hecha", 'd': "descartada", 'f': "fallada (espera a una persona)"} // idioma: no

// Avance se cumple cuando alguna tarea del plan termina, se descarta o falla desde desde (sin él, desde ahora) o cuando el plan
// está terminado.
func Avance(desde string, p Plan) (Resultado, error) {
	antes, err := leer(cursorPlan, desde)
	if err != nil {
		return Resultado{}, err
	}
	if p.Total == 0 {
		return Resultado{Imposible: "no tiene sub-tareas: no hay un plan que esperar.", Motivo: MotivoSinPlan}, nil // idioma: no
	}
	ahora := marcas{}
	for _, t := range p.Tasks {
		if letra := letraDe(t.State); letra != 0 {
			ahora[t.Number] = letra
		}
	}
	if antes == nil { // sin cursor, lo que ya estaba no es novedad
		antes = ahora
	}
	van := fmt.Sprintf("Van %d de %d hechas", p.Done, p.Total) // idioma: no
	r := Resultado{Cursor: ahora.cursor(cursorPlan)}
	var dicho []string
	for _, n := range nuevas(antes, ahora) {
		dicho = append(dicho, fmt.Sprintf("#%d %s", n, nombreDeLetra[ahora[n]]))
	}
	switch {
	case p.Done+p.Discarded >= p.Total:
		r.Hecho, r.Motivo = fmt.Sprintf("el plan está terminado: %d hechas y %d descartadas de %d.", p.Done, p.Discarded, p.Total), MotivoPlanHecho // idioma: no
	case len(dicho) > 0:
		r.Hecho, r.Motivo = "el plan avanzó: "+strings.Join(dicho, ", ")+". "+van+".", MotivoPlanAvanzo // idioma: no
	case p.Failed > 0 && p.InProgress == 0 && p.Pending == 0:
		r.Imposible, r.Motivo = fmt.Sprintf("no avanzará solo: %d fallaron y lo demás espera. %s.", p.Failed, van), MotivoPlanParado // idioma: no
	default:
		r.Falta = fmt.Sprintf("que termine alguna tarea del plan (van %d de %d, %d en curso)", p.Done, p.Total, p.InProgress) // idioma: no
		r.Cursor = comunes(antes, ahora).cursor(cursorPlan)
	}
	return r, nil
}

// UnIssue es lo que se mira de GET …/issues/{number} para esperar a que se cierre.
type UnIssue struct {
	Number      int    `json:"number"`
	State       string `json:"state"`
	StateReason string `json:"state_reason"`
	DuplicateOf int    `json:"duplicate_of"`
	ClosedByTx  uint64 `json:"closed_by_tx"`
	Project     string `json:"closed_by_project"` // el del @N, si no es el del issue
	Blocked     bool   `json:"blocked"`
	Comments    int    `json:"comments"`
	MovedTo     *struct {
		Project string `json:"project"`
		Number  int    `json:"number"`
	} `json:"moved_to"`
	Lands []struct {
		Tx         uint64 `json:"tx"`
		Project    string `json:"project"`
		WaitsGreen bool   `json:"waits_green"`
	} `json:"lands"`
	// Queue solo lo ven los miembros.
	Queue *struct {
		Agent     string `json:"agent"`
		Waiting   string `json:"waiting"`
		Exhausted bool   `json:"exhausted"`
	} `json:"queue"`
}

// Comentario mira si en el issue hay comentarios nuevos desde `antes` (cuántos había al empezar a esperar).
func Comentario(x UnIssue, antes int) Resultado {
	if m := x.MovedTo; m != nil {
		return Resultado{Imposible: fmt.Sprintf("#%d se transfirió a %s#%d: espéralo allí.", x.Number, m.Project, m.Number), Motivo: MotivoTransferido} // idioma: no
	}
	if x.Comments > antes {
		return Resultado{Hecho: fmt.Sprintf("#%d tiene %d comentarios nuevos: léelos.", x.Number, x.Comments-antes), Motivo: MotivoNovedades} // idioma: no
	}
	if x.State == "closed" {
		return Resultado{Imposible: fmt.Sprintf("#%d se cerró sin comentarios nuevos.", x.Number), Motivo: MotivoCerrada} // idioma: no
	}
	return Resultado{Falta: fmt.Sprintf("un comentario nuevo en #%d", x.Number)} // idioma: no
}

// Cierre se cumple cuando el issue se cierra hecho. Es imposible si se cerró sin hacerse, se transfirió o agotó sus intentos en
// la cola. No lleva cursor: se mira cómo está, no lo que cambió.
func Cierre(x UnIssue) Resultado {
	if m := x.MovedTo; m != nil {
		return Resultado{Imposible: fmt.Sprintf("#%d se transfirió a %s#%d: espéralo allí.", x.Number, m.Project, m.Number), Motivo: MotivoTransferido} // idioma: no
	}
	if x.State == "closed" {
		switch {
		case x.StateReason == "duplicate" && x.DuplicateOf > 0:
			return Resultado{Imposible: fmt.Sprintf("#%d se cerró como duplicado de #%d.", x.Number, x.DuplicateOf), Motivo: MotivoDuplicado} // idioma: no
		case x.StateReason == "duplicate" || x.StateReason == "not_planned":
			return Resultado{Imposible: fmt.Sprintf("#%d se cerró sin hacerse.", x.Number), Motivo: MotivoSinHacer} // idioma: no
		case x.ClosedByTx > 0 && x.Project != "":
			return Resultado{Hecho: fmt.Sprintf("#%d se cerró con @%d de %s.", x.Number, x.ClosedByTx, x.Project), Motivo: MotivoResuelto} // idioma: no
		case x.ClosedByTx > 0:
			return Resultado{Hecho: fmt.Sprintf("#%d se cerró con @%d.", x.Number, x.ClosedByTx), Motivo: MotivoResuelto} // idioma: no
		}
		return Resultado{Hecho: fmt.Sprintf("#%d está cerrado.", x.Number), Motivo: MotivoResuelto} // idioma: no
	}
	falta := fmt.Sprintf("que se cierre #%d", x.Number) // idioma: no
	for _, l := range x.Lands {
		if l.WaitsGreen && l.Tx > 0 && l.Project == "" {
			return Resultado{Falta: falta + fmt.Sprintf(": ya entró @%d y lo cerrará cuando pasen las pruebas", l.Tx)} // idioma: no
		}
	}
	switch q := x.Queue; {
	case q != nil && q.Exhausted:
		return Resultado{Imposible: fmt.Sprintf("#%d agotó sus intentos en la cola y espera a una persona.", x.Number), Motivo: MotivoAgotado} // idioma: no
	case q != nil && q.Agent != "":
		return Resultado{Falta: falta + " (lo tiene un agente)", Ajeno: q.Agent} // idioma: no
	case q != nil && q.Waiting != "":
		return Resultado{Falta: falta + " (en la cola, sin repartirse)", Ajeno: q.Waiting} // idioma: no
	case q != nil:
		return Resultado{Falta: falta + " (libre en la cola)"} // idioma: no
	case x.Blocked:
		return Resultado{Falta: falta + " (lo bloquea otro issue)"} // idioma: no
	}
	return Resultado{Falta: falta}
}
