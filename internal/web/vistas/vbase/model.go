package vbase

import (
	"fmt"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/store"
	"maps"
	"net/url"
	"time"
)

// Status es el estado vivo del tronco de un proyecto, lo que enseña la franja de estado.
type Status struct {
	Tip        uint64
	Green      uint64 // 0 si todavía no hay @verde
	GreenFull  uint64
	GreenScope string
	Unverified int
	Declared   int // cambios subidos con jig por encima del verde: ni probados aquí ni pendientes
	Incident   bool
	Held       int             // cambios retenidos sin revertir (jigd.Held)
	Back       int             // retenidos ya revertidos de los que volvió parte
	Red        map[uint64]bool // de los retenidos, los que siguen rompiendo las pruebas: no están «sin probar»
	Verifying  bool
	Busy       int
	Folders    []jigd.Folder
	Reverts    map[uint64]uint64 // @N revertido -> @N de su reversión en pie
	Restored   map[uint64]bool   // @N cuya reversión se revirtió: están en pie aunque jig diga `reverted_by`
	ByVerifier map[uint64]bool   // @N de las reversiones que se sabe que hizo el verificador (jigd.Show.ByVerifier)
	VerifyOn   bool
	VerifyMode string       // manual | idle | continuous
	Prueba     jigd.Pruebas // quién prueba lo que entra; decide qué se puede prometer

	SinConexion bool // desde esta instalación todavía no se puede conectar ninguna máquina de pruebas
}

// apply pone sobre lo que dijo el verificador el estado efectivo de las reversiones (deployments.Effective).
func (st *Status) Apply(by map[uint64]uint64, restored map[uint64]bool) {
	maps.Copy(st.Reverts, by)
	for tx := range restored {
		delete(st.Reverts, tx)
	}
	st.Restored = restored
}

// sinRunner: nadie va a probar lo que entra porque no hay ningún runner. Con la verificación apagada conectar uno no arregla nada.
func (st Status) SinRunner() bool { return st.Prueba == jigd.PruebasNadie && st.VerifyOn }

// pendienteSinRunner: además queda algo sin cubrir (o no hay @verde), así que el verde que haya no habla de la punta.
func (st Status) PendienteSinRunner() bool {
	return st.SinRunner() && (st.Green == 0 && st.Declared == 0 || st.Unverified > 0)
}

// avisoSinRunner es la frase de sinRunner: no habla de conectar un runner donde no se puede.
func (st Status) AvisoSinRunner() string {
	if st.SinConexion {
		return jigd.SinMaquinas
	}
	return jigd.SinRunner
}

// porQueSigueSinProbar explica un @N sin cubrir. Solo con PruebasSolas está en cola: en lo demás no hay turno que esperar.
func (st Status) porQueSigueSinProbar() string {
	switch {
	case st.SinRunner():
		return st.AvisoSinRunner()
	case st.Prueba == jigd.PruebasNadie:
		return jigd.SinVerificacion
	case st.Prueba == jigd.PruebasAlConectar:
		return "Sin probar. " + jigd.ProbaraAlConectar
	case st.Prueba == jigd.PruebasAMano:
		return "Sin probar: se prueba cuando alguien lo pide."
	case st.Prueba == jigd.PruebasSolas:
		return "En cola: todavía no le ha tocado probarse."
	}
	return "Entró al tronco sin probar."
}

// TxState dice dónde está un @N respecto al verde.
type TxState struct {
	Kind   string // probado, sin-probar, en-rojo, declarado, revertido, reversion, importado
	Label  string
	Detail string
	// Declared: subido con jig, sea cual sea su estado; uno sin archivos se dice «sin archivos publicados».
	Declared bool
}

func (st Status) StateOf(r jigd.Record) TxState {
	s := st.stateOf(r)
	s.Declared = r.Declared()
	return s
}

func (st Status) stateOf(r jigd.Record) TxState {
	switch {
	case r.Kind.Type == "revert" && r.Kind.Of != nil:
		detail := "" // a mano, la etiqueta y el apartado «Deshace» ya lo dicen
		if st.ByVerifier[r.Tx] {
			detail = "El servidor revirtió ese cambio al buscar al culpable."
		}
		return TxState{Kind: "reversion", Label: fmt.Sprintf("reversión de @%d", *r.Kind.Of), Detail: detail}
	case st.Reverts[r.Tx] != 0:
		detail := fmt.Sprintf("Se deshizo con @%d.", st.Reverts[r.Tx])
		if st.ByVerifier[st.Reverts[r.Tx]] {
			detail = "Las pruebas fallaron y el servidor lo revirtió."
		}
		return TxState{Kind: "revertido", Label: fmt.Sprintf("revertido en @%d", st.Reverts[r.Tx]), Detail: detail}
	case r.RevertedBy != nil && !st.Restored[r.Tx]:
		return TxState{Kind: "revertido", Label: fmt.Sprintf("revertido en @%d", *r.RevertedBy), Detail: fmt.Sprintf("Se deshizo con @%d.", *r.RevertedBy)}
	case st.Red[r.Tx]:
		return TxState{Kind: "en-rojo", Label: "en rojo", Detail: "Las pruebas fallan y señalan a este cambio, pero el servidor no lo revierte solo: decide una persona en Pruebas, Verificación."}
	case r.Declared(): // antes que el verde: lo declarado nunca sale como probado
		return TxState{Kind: "declarado", Label: "declarado", Detail: "Subido con jig: es lo que declara el origen. Este servidor no lo ha probado."}
	case st.GreenFull != 0 && r.Tx <= st.GreenFull:
		return TxState{Kind: "probado", Label: "probado", Detail: fmt.Sprintf("Cubierto por @verde-completo en @%d.", st.GreenFull)}
	case st.Green != 0 && r.Tx <= st.Green:
		return TxState{Kind: "probado", Label: "probado", Detail: fmt.Sprintf("Cubierto por @verde en @%d.", st.Green)}
	default:
		return TxState{Kind: "sin-probar", Label: "sin probar", Detail: st.porQueSigueSinProbar()}
	}
}

// TrunkRow es una fila de la lista del Tronco.
type TrunkRow struct {
	Tx       uint64
	Agent    string
	Model    string
	Motive   string
	Task     string
	Files    int
	At       time.Time
	State    TxState
	IsGreen  bool // @verde está aquí
	IsTip    bool
	RevertOf uint64
	Chain    string // cadena de reversión: «@30 → revertido por @34 → arreglado por @42» (vivo.go)
	// Aparte: en un cambio unido desde una propuesta, quién la unió y quién más aportó (Agent es quien propuso).
	Aparte string
}

// TrunkPage es una página de la lista del Tronco.
type TrunkPage struct {
	Rows   []TrunkRow
	Total  int64
	NextTo uint64 // 0 si no hay más
	Agent  string
	Agents []string
	Stale  bool       // el índice va detrás de la punta
	X      TrunkExtra // etiquetas, comentarios y revisión de cada fila (conversation.go)
	// Vivo (tronco_vivo.go): páginas alineadas por rangos, banda del verde y filtros de tarea y ruta.
	Marks map[int]string // índice de fila -> marca previa: «pendiente» (sin probar) o «verde» (probado hasta aquí)
	Newer uint64         // @N final de la página más nueva (0 = la última); solo sin filtros
	Block string         // «@41 a @80»
	Tasks []Opt
	Task  string
	Path  string
	// PathCut: la ruta tiene más cambios de los que mira el filtro (trunkPathLimit).
	PathCut bool
}

// Change es todo lo que enseña la página de un cambio @N.
type Change struct {
	Show       jigd.Show
	State      TxState
	Notes      string // HTML ya seguro (markdown de la nota del agente)
	NotesRaw   string
	Zones      []ZoneRow       // zonas protegidas que tocó o por las que esperó (zonas.go)
	Approval   *ChangeApproval // la aprobación por la que entró, si la hubo
	RevertedBy uint64
	Verified   string
	Files      []jigd.Change
	Prev, Next uint64
	Tip        uint64
	LinksOut   []jigd.Link
	LinksIn    []jigd.Link
	// Autolinks son las referencias automáticas del proyecto (referencias.go).
	Autolinks []md.Autolink
	// Message es lo que el mensaje del cambio trae además de su título (Show.Motive), con sus saltos.
	Message string
}

// ProjectRef agrupa lo que casi todas las páginas de un proyecto necesitan.
type ProjectRef struct {
	Org     store.Organization
	Project store.Project
	// Trunk es el tronco que se está mirando en Código, Tronco e Historia; "" es principal (code_troncos.go).
	Trunk string
}

// Base es la ruta del proyecto: /equipo/jig.
func (r ProjectRef) Base() string {
	return "/" + url.PathEscape(r.Org.Slug) + "/" + url.PathEscape(r.Project.Slug)
}
