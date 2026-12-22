package issues

import (
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/jigd"
)

// Live es el estado vivo de un issue abierto que tiene agentes: en qué carpeta lo trabajan, qué lands suyos lleva el tronco,
// cuáles esperan @verde y qué reparos siguen abiertos sobre ellos. Se calcula al pedir la página y cada pocos segundos desde el
// fragmento htmx; no guarda nada.
type Live struct {
	Agents     []string       // agentes asignados
	Working    []Working      // carpetas que lo trabajan ahora (WorkingOn)
	Recent     []LandLink     // últimos lands de esos agentes sobre el issue, del más nuevo al más viejo (hasta 3)
	Unverified []LandLink     // lands del issue que aún no cubre @verde (y no se revirtieron)
	Concerns   []jigd.Concern // reparos abiertos sobre @N del issue
	Delivered  bool           // un cambio que lo arregla ya está en el tronco y el issue todavía no se ha cerrado por él
	waiting    bool           // ese cierre espera a @verde
}

// recentLands es cuántos lands del agente enseña el panel.
const recentLands = 3

// Visible dice si el panel tiene algo que contar: un agente asignado o una carpeta trabajándolo.
func (l Live) Visible() bool { return len(l.Agents) > 0 || len(l.Working) > 0 }

// AwaitingGreen dice si ya entró un cambio que lo arregla y el issue se cerrará cuando @verde lo cubra (lo decidido al entrar).
func (l Live) AwaitingGreen() bool { return l.waiting }

// Idle dice si hay agentes asignados pero nadie lo está haciendo ni lo entregó: toca pasarles el encargo.
func (l Live) Idle() bool { return len(l.Agents) > 0 && !l.Busy() && !l.Delivered }

// Busy dice si alguna carpeta lo trabaja ahora (lo que marca «trabajando» en la lista).
func (l Live) Busy() bool { return len(l.Working) > 0 }

// LiveOf arma el estado vivo de un issue. `f` son las carpetas de jigd; `concerns`, los reparos abiertos del tablero; `green` es
// el @N del @verde (0 si no hay) y `verifyOn` si el proyecto tiene verificador (sin él, un land cuenta como verde al entrar).
// Un issue cerrado no tiene estado vivo.
func LiveOf(f jigd.Folders, concerns []jigd.Concern, green uint64, verifyOn bool, slug string, i Issue, lands []LandLink) Live {
	if !i.Open() {
		return Live{}
	}
	var l Live
	involved := map[string]bool{}
	for _, a := range i.Assignees {
		if a.Kind == "agent" {
			l.Agents = append(l.Agents, a.Name)
			involved[strings.ToLower(a.Name)] = true
		}
	}
	l.Working = WorkingOn(f, slug, i.Number, i.Assignees)
	for _, w := range l.Working {
		involved[strings.ToLower(w.Agent)] = true
	}
	txs := map[uint64]bool{}
	for _, k := range lands {
		if k.Project != "" || k.Hidden {
			continue // un land de otro proyecto no se compara con el @verde de este
		}
		txs[k.Tx] = true
		if involved[strings.ToLower(k.Agent)] && len(l.Recent) < recentLands {
			l.Recent = append(l.Recent, k)
		}
		if k.Rel == "fixes" && k.State == "pending" && k.RevertedBy == 0 {
			l.Delivered = true
			l.waiting = l.waiting || EsperaVerde(k.CloseWhen)
		}
		if k.State != "reverted" && k.State != "skipped" && k.RevertedBy == 0 && verifyOn && k.Tx > green {
			l.Unverified = append(l.Unverified, k)
		}
	}
	for _, c := range concerns {
		if txs[c.Tx] {
			l.Concerns = append(l.Concerns, c)
		}
	}
	return l
}

// WorkingSet dice qué issues de la lista tienen una carpeta trabajándolos ahora (para marcar «trabajando» en cada fila).
// `folders` da las carpetas de jigd y el slug de jig del proyecto de un issue (false si no se pueden leer).
func WorkingSet(folders func(projectID uuid.UUID) (jigd.Folders, string, bool), items []Issue) map[string]bool {
	out := map[string]bool{}
	for _, i := range items {
		if !i.Open() {
			continue
		}
		f, slug, ok := folders(i.ProjectID)
		if !ok {
			continue
		}
		if len(WorkingOn(f, slug, i.Number, i.Assignees)) > 0 {
			out[WorkingKey(i)] = true
		}
	}
	return out
}

// WorkingKey identifica un issue en el conjunto de WorkingSet (el número solo no basta entre proyectos).
func WorkingKey(i Issue) string { return i.ProjectID.String() + "#" + strconv.Itoa(i.Number) }
