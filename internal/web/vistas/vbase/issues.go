package vbase

import (
	"github.com/a-h/templ"
	"github.com/google/uuid"
	"jighub/internal/issueload"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"net/url"
	"strconv"
)

func IssueBase(ref ProjectRef, n int) string { return ref.Base() + "/issues/" + strconv.Itoa(n) }

type IssuePerms struct {
	Comment bool // project.comment
	Triage  bool // project.land
	Admin   bool // project.settings
}

// IssueListVM es el dato de la lista de issues.
type IssueListVM struct {
	Page
	Unseen      map[int]int                   // comentarios nuevos desde tu última visita, por número
	Refs        map[uuid.UUID]templ.Component // referencias automáticas de cada título, que van a su lado
	Estimates   bool                          // el proyecto estima: se puede ordenar por estimación
	Perms       IssuePerms
	Q           issues.Query
	QText       string
	Res         issues.Result
	Labels      []labels.Label
	Milestones  []issues.Milestone
	People      []issues.Candidate
	Types       []issues.Type // tipos de issue; la lista completa solo la ve quien hace triaje
	Unknown     bool          // la búsqueda nombra una etiqueta u hito que no existe
	AnyIssue    bool          // el proyecto tiene issues (aunque este filtro no devuelva ninguno)
	Base        string
	Member      bool // ve la cola de agentes
	OpenTotal   int
	ClosedTot   int
	Working     map[string]bool      // issues con una carpeta trabajándolos ahora (issues.WorkingKey); vacío para un anónimo
	Marked      map[int]bool         // issues que llegan marcados (los que un lote rechazó), para no perder la selección
	Saved       []issues.SavedFilter // los filtros guardados que ve quien mira (filtros.go)
	FiltersBase string
	Report      *BulkReportVM    // qué pasó con cada issue en el último lote
	BulkDo      string           // la acción de ese lote, que vuelve elegida en la barra
	Targets     []TransferTarget // a qué proyectos puede mover varios quien hace triaje
	// TargetsUnread: no se pudieron leer los destinos.
	TargetsUnread bool

	Prueba jigd.Pruebas // quién prueba lo que entra: qué se dice de `fixes #N`
}

func IssuesHref(base string, q string) string {
	return base + "?q=" + url.QueryEscape(q)
}

// IssueVM es el dato de la página de un issue. Reutiliza ChangeVM para la conversación, las etiquetas y los enlaces.
type IssueVM struct {
	ChangeVM
	Welcome     *Welcome // a quien abrió este issue, si es lo primero que hace en el proyecto
	Issue       issues.Issue
	RequestHref string // su pedido, si allí dejaron una prueba o archivos
	Perms       IssuePerms
	CanEdit     bool   // título y descripción: triaje, o quien lo abrió si D36 le deja
	CanClose    bool   // el botón de cerrar o reabrir: igual; D36 solo limita reabrir
	AuthorNote  string // a quien lo abrió, por qué no puede reescribirlo o reabrirlo (D36)
	GateNote    string // por qué los límites del proyecto le frenan escribir ahora
	CanSplit    bool   // «Partir en tareas» (issues_plan.go)
	NoReturn    bool   // quien lo abrió puede cerrarlo, pero no podrá reabrirlo: se le dice antes
	NeedsReason bool   // quien lo abrió lo reabre solo diciendo qué sigue fallando (lo cerró un cambio)
	CanComment  bool   // false en un issue bloqueado sin triaje
	// CanPurgeTitles: puede eliminar títulos anteriores (borrado.go).
	CanPurgeTitles bool
	Salida         *Salida // cerrado por un cambio de este proyecto: en qué versión y entornos está ya
	Lands          []issues.LandLink
	VerifyMode     string // modo del verificador ("" si no hay); solo se lee cuando un land espera @verde
	EstimateScale  string // escala de estimación del proyecto; vacía si no estima
	Live           IssueLiveVM
	People         []issues.Candidate
	Estados        map[string]StatusVM // de los asignados y de a quién se puede asignar, lo que quien mira ve
	Milestones     []issues.Milestone
	Types          []issues.Type // solo con triaje
	Duplicates     []issues.Issue
	Next           string
	Rel            issues.Relations    // padre, hijos y dependencias
	Cross          issues.CrossList    // dependencias con otros proyectos que quien mira puede leer (issues_cross.go)
	CrossManage    map[uuid.UUID]bool  // en cuáles de esos proyectos puede quitarlas
	Tree           issues.Tree         // los sub-issues de todos los niveles
	Plan           issues.PlanProgress // en qué van los hijos directos de este proyecto
	Cost           *issues.Cost        // cuánto costó; solo para miembros (coste.go)
	Sub            issues.Subscription // si quien mira sigue el issue o lo silenció (solo con cuenta)
	ToDisc         IssueToDiscVM       // convertirlo en discusión, o en cuál se convirtió (convertir_discusion.go)
	// Transfer es de dónde vino y a dónde fue el issue si se transfirió; Targets, los proyectos a los que quien tiene triaje puede
	// transferirlo (vacío: no hay a dónde).
	Transfer issues.TransferInfo
	Targets  []TransferTarget
	// TargetsUnread: no se pudieron leer los destinos. UnreadCited: proyectos citados que no se pudieron consultar.
	TargetsUnread bool
	UnreadCited   map[uuid.UUID]bool
	Queue         IssueQueueState // la cola de agentes; solo con triaje
	Claim         *ClaimBoxVM     // quién dijo «me encargo» (apartar.go); nil si no hay nada que enseñar
	Original      bool            // se pidió el original de un issue transferido (?original), no la redirección

	// Espera dice, para cada proyecto con un `fixes` que espera @verde, cómo están sus pruebas ahora (clave: LandLink.Project;
	// vacía, el propio). Un proyecto que quien mira no puede leer no se consulta.
	Espera map[string]EsperaPruebas
	// CanLinkName: quien mira puede vincular nombres de jig a cuentas (administra la organización).
	CanLinkName bool
	// Linked son los autores importados que confirmaron desde su cuenta quiénes son aquí (solo en un issue importado).
	Linked []issueload.Link
}
