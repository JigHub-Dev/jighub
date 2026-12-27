package vbase

import (
	"context"
	"maps"
	"net/url"
	"strconv"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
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
	IncidentID int64 // el abierto, para enlazarlo; 0 si no se sabe
	// IncidentTrunk es el tronco de ese incidente; "" es principal, que es el único con página de incidente.
	IncidentTrunk string
	Held          int             // cambios retenidos sin revertir (jigd.Held)
	Back          int             // retenidos ya revertidos de los que volvió parte
	Red           map[uint64]bool // los que siguen rompiendo las pruebas (retenidos o sospechosos de un incidente): no están «sin probar»
	Verifying     bool
	Busy          int
	Folders       []jigd.Folder
	Reverts       map[uint64]uint64 // @N revertido -> @N de su reversión en pie
	Restored      map[uint64]bool   // @N cuya reversión se revirtió: están en pie aunque jig diga `reverted_by`
	ByVerifier    map[uint64]bool   // @N de las reversiones que se sabe que hizo el verificador (jigd.Show.ByVerifier)
	VerifyOn      bool
	VerifyMode    string       // manual | idle | continuous
	Prueba        jigd.Pruebas // quién prueba lo que entra; decide qué se puede prometer

	SinConexion bool // desde esta instalación todavía no se puede conectar ninguna máquina de pruebas
	SinVerde    bool // las pruebas fallan y nunca hubo verde (jigd.NeverGreen): no hay turno ni culpable
}

// apply pone sobre lo que dijo el verificador el estado efectivo de las reversiones (deployments.Effective).
func (st *Status) Apply(by map[uint64]uint64, restored map[uint64]bool) {
	maps.Copy(st.Reverts, by)
	for tx := range restored {
		delete(st.Reverts, tx)
	}
	st.Restored = restored
}

// MarkRed apunta que tx sigue rompiendo las pruebas.
func (st *Status) MarkRed(tx uint64) {
	if st.Red == nil {
		st.Red = map[uint64]bool{}
	}
	st.Red[tx] = true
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

// enEspanol es el contexto de lo que todavía se pide sin petición: sale como antes, en español.
var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

// avisoSinRunnerCtx es AvisoSinRunner en el idioma de quien mira.
func (st Status) AvisoSinRunnerCtx(ctx context.Context) string {
	if st.SinConexion {
		return textos.ProyectoVariosSinMaquinas.T(ctx)
	}
	return textos.ProyectoVariosNingunRunner.T(ctx)
}

// porQueSigueSinProbar explica un @N sin cubrir. Solo con PruebasSolas está en cola: en lo demás no hay turno que esperar.
func (st Status) porQueSigueSinProbar(ctx context.Context) string {
	switch {
	case st.SinVerde:
		return textos.SinVerdeTodavia.T(ctx)
	case st.SinRunner():
		return st.AvisoSinRunnerCtx(ctx)
	case st.Prueba == jigd.PruebasNadie:
		return textos.ProyectoVariosSinVerificacion.T(ctx)
	case st.Prueba == jigd.PruebasAlConectar:
		return textos.ProyectoVariosProbaraAlConectar.T(ctx)
	case st.Prueba == jigd.PruebasAMano:
		return textos.ProyectoVariosSinProbarAMano.T(ctx)
	case st.Prueba == jigd.PruebasSolas:
		return textos.ProyectoVariosEnColaTurno.T(ctx)
	}
	return textos.ProyectoVariosEntroSinProbar.T(ctx)
}

// TxState dice dónde está un @N respecto al verde.
type TxState struct {
	Kind   string // probado, sin-probar, en-rojo, declarado, revertido, reversion, importado
	Label  string
	Detail string
	// Declared: subido con jig, sea cual sea su estado; uno sin archivos se dice «sin archivos publicados».
	Declared bool
}

func (st Status) StateOf(r jigd.Record) TxState { return st.StateOfCtx(enEspanol, r) }

// StateOfCtx es StateOf con Label y Detail en el idioma de quien mira.
func (st Status) StateOfCtx(ctx context.Context, r jigd.Record) TxState {
	s := st.stateOf(ctx, r)
	s.Declared = r.Declared()
	return s
}

func (st Status) stateOf(ctx context.Context, r jigd.Record) TxState {
	switch {
	case r.Kind.Type == "revert" && r.Kind.Of != nil:
		detail := "" // a mano, la etiqueta y el apartado «Deshace» ya lo dicen
		if st.ByVerifier[r.Tx] {
			detail = textos.ProyectoVariosRevertidoAlBuscar.T(ctx)
		}
		return TxState{Kind: "reversion", Label: textos.ProyectoVariosReversionDe.T(ctx, int(*r.Kind.Of)), Detail: detail}
	case st.Reverts[r.Tx] != 0:
		detail := textos.ProyectoVariosSeDeshizo.T(ctx, st.Reverts[r.Tx])
		if st.ByVerifier[st.Reverts[r.Tx]] {
			detail = textos.ProyectoVariosFallaronYRevirtio.T(ctx)
		}
		return TxState{Kind: "revertido", Label: textos.ProyectoVariosRevertidoEn.T(ctx, st.Reverts[r.Tx]), Detail: detail}
	case r.RevertedBy != nil && !st.Restored[r.Tx]:
		return TxState{Kind: "revertido", Label: textos.ProyectoVariosRevertidoEn.T(ctx, *r.RevertedBy), Detail: textos.ProyectoVariosSeDeshizo.T(ctx, *r.RevertedBy)}
	case st.Red[r.Tx]:
		return TxState{Kind: "en-rojo", Label: textos.ProyectoVariosEnRojoMin.T(ctx), Detail: textos.ProyectoVariosEnRojoExplica.T(ctx)}
	case r.Declared(): // antes que el verde: lo declarado nunca sale como probado
		return TxState{Kind: "declarado", Label: textos.ProyectoVariosDeclarado.T(ctx), Detail: textos.ProyectoVariosDeclaradoExplica.T(ctx)}
	case st.GreenFull != 0 && r.Tx <= st.GreenFull:
		return TxState{Kind: "probado", Label: textos.ProyectoVariosProbado.T(ctx), Detail: textos.ProyectoVariosCubiertoCompleto.T(ctx, st.GreenFull)}
	case st.Green != 0 && r.Tx <= st.Green:
		return TxState{Kind: "probado", Label: textos.ProyectoVariosProbado.T(ctx), Detail: textos.ProyectoVariosCubiertoVerde.T(ctx, st.Green)}
	default:
		return TxState{Kind: "sin-probar", Label: textos.ProyectoVariosSinProbar.T(ctx), Detail: st.porQueSigueSinProbar(ctx)}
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
	// GitAuthor: en lo subido desde git, el autor de la confirmación; se enseña en vez de Agent, que es quien subió.
	GitAuthor string
	// De: en un cambio unido, la propuesta de la que viene (Motive es entonces solo su título).
	De DeLaPropuesta
}

// DeLaPropuesta es lo que va al lado del título de un cambio unido. Sin Texto, el cambio no vino de una propuesta.
type DeLaPropuesta struct {
	Texto  string
	Numero int
	Propia bool   // la propuesta es de este proyecto
	De     string // «org/proyecto» del original, si es suya y cualquiera lo ve
}

// Href lleva a la propuesta desde el proyecto de base; vacío si está en un original que no se puede nombrar.
func (d DeLaPropuesta) Href(base string) string {
	switch {
	case d.Numero == 0:
		return ""
	case d.Propia:
		return base + "/propuestas/" + strconv.Itoa(d.Numero)
	case d.De != "":
		return "/" + d.De + "/propuestas/" + strconv.Itoa(d.Numero)
	}
	return ""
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
	De         DeLaPropuesta // de qué propuesta viene; Show.Motive es entonces solo su título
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
