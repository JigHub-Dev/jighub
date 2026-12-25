package vtrabajo

import (
	"github.com/google/uuid"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/web/static"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
	"strconv"
	"time"
)

// queryWith devuelve la búsqueda canónica después de cambiar algo (para los enlaces de filtros y orden).
func queryWith(q issues.Query, f func(*issues.Query)) string {
	q.Page = 0
	f(&q)
	return q.String()
}

// hrefWith es el enlace a la lista con un filtro cambiado.
func hrefWith(vm vbase.IssueListVM, what, val string) string {
	return vbase.IssuesHref(vm.Base, queryWith(vm.Q, func(q *issues.Query) {
		switch what {
		case "state":
			q.State = val
		case "label":
			q.Labels = append(append([]string{}, q.Labels...), val)
		case "assignee":
			q.Assignee, q.Assignees, q.AssigneeKind = val, nil, ""
		case "agents":
			q.Assignee, q.Assignees, q.AssigneeKind = "", nil, "agent"
		case "milestone":
			q.Milestone = val
		case "kind":
			q.Kind = val
		case "type":
			q.TypeName = val
		case "sort":
			q.Sort = val
		}
	}))
}

func assigneeOption(p issues.Candidate) string {
	if p.Kind == "agent" {
		return p.Name + " (agente)"
	}
	return p.Name
}

func iconosURL() string { return static.URL("iconos.svg") }

// islandVersion cambia en cada pintado: el morph de htmx no toca una isla montada cuyo data-src sea el mismo, así que sin esto
// cambiar de vista o filtrar un tablero dejaba en pantalla las tarjetas anteriores.
func islandVersion() string { return strconv.FormatInt(time.Now().UnixNano(), 36) }

// IssueNewVM es el dato del formulario de un issue nuevo.
type IssueNewVM struct {
	vbase.Page
	Perms     vbase.IssuePerms
	Templates []issues.Template
	Blank     bool                 // se ofrece «Issue en blanco» (el proyecto no lo desactivó en config.yml)
	Links     []issues.ContactLink // enlaces de contacto de config.yml
	// TemplatesFrom es «org/perfil» cuando las plantillas son las que la organización pone a sus proyectos.
	TemplatesFrom string
	Warnings      []issues.Warning // archivos de plantilla que no valen; solo los ve quien mantiene el proyecto
	Chosen        *issues.Template
	Title         string
	TitleError    string
	Body          string
	Answers       issues.Answers    // plantilla con formulario: lo escrito en cada campo, por id
	Errors        map[string]string // errores por id de campo; la clave "" es de todo el formulario
	Info          map[int]string    // HTML de los textos informativos del formulario, por posición del campo
	Labels        []labels.Label
	Picked        map[uuid.UUID]bool
	Milestones    []issues.Milestone
	People        []issues.Candidate
	From          string   // comentario del que parte: viaja por el selector de plantillas en lugar de su cita
	CopyOf        int      // issue que se copia (`?copia=`): también viaja en lugar de su texto
	Assignees     []string // asignados preseleccionados
	Milestone     string   // hito preseleccionado
	Types         []issues.Type
	TypeName      string // tipo preseleccionado
	Base          string
	Contrib       vcomunidad.ContribLinks // lo que pide el proyecto a quien abre un issue
	Welcome       *vbase.Welcome          // el saludo del proyecto, si es la primera vez
}

// cuentaVinculadaDespues es un `fixes` que entró sin cuenta y cuyo nombre se vinculó más tarde.
const CuentaVinculadaDespues = "sin_cuenta_al_entrar"

// BoardCard es una tarjeta del tablero tal como la lee la isla.
type BoardCard struct {
	ID        string   `json:"id"`  // lo que el servidor entiende al mover la tarjeta ({mover}/{id}/mover)
	Ref       string   `json:"ref"` // lo que ve la persona junto al título: #12, acuario#12 o borrador
	Title     string   `json:"titulo"`
	Kind      string   `json:"tipo"`
	Col       string   `json:"col"`
	Href      string   `json:"href,omitempty"`
	Closed    bool     `json:"cerrado,omitempty"`
	Extras    []string `json:"extras,omitempty"`
	Labels    []string `json:"etiquetas"`
	Colors    []string `json:"colores"`
	Assignees []string `json:"asignados"`
	Agents    []bool   `json:"agentes"`
	Comments  int      `json:"comentarios"`
	Reason    string   `json:"motivo,omitempty"`
	Milestone string   `json:"hito,omitempty"`
	SubDone   int      `json:"subCerrados,omitempty"`  // sub-issues cerrados
	SubTotal  int      `json:"subTotal,omitempty"`     // sub-issues
	Blocked   int      `json:"bloqueadores,omitempty"` // bloqueadores abiertos (>0: bloqueado)
	Points    float64  `json:"puntos,omitempty"`       // para la suma de la columna (tableros de planificación)
}

// BoardCol es una columna: id para el servidor, título para la persona.
type BoardCol struct {
	ID    string `json:"id"`
	Title string `json:"titulo"`
	Hint  string `json:"ayuda,omitempty"`
	// Con tope: cuántas tarjetas hay de más sin pintar, y los enlaces para verlas (más en el tablero, o todas en la lista).
	Rest int    `json:"resto,omitempty"`
	More string `json:"mas,omitempty"`
	All  string `json:"todas,omitempty"`
	// Tableros de planificación: límite de la columna y cuántos de sus ítems deja fuera el filtro (cuentan para el límite).
	Max int `json:"limite,omitempty"`
	Out int `json:"fuera,omitempty"`
	// RestPoints es lo que suman las que no se pintan.
	RestPoints float64 `json:"puntosResto,omitempty"`
}

// BoardData es lo que se entrega a la isla.
type BoardData struct {
	Mode  string      `json:"modo"`
	Group string      `json:"grupo,omitempty"`
	Move  string      `json:"mover"`
	Cols  []BoardCol  `json:"columnas"`
	Cards []BoardCard `json:"tarjetas"`
	Can   bool        `json:"puede"`
	// Unit es cómo se llama lo que suman las columnas («Puntos» o el campo de esfuerzo); vacío si no hay nada que sumar.
	Unit string `json:"unidad,omitempty"`
	// Order dice que las tarjetas se pueden reordenar dentro de una columna (el servidor guarda el orden manual).
	Order bool `json:"ordena,omitempty"`
	// Select pone una casilla en cada tarjeta, para cambiar varias a la vez (tableros de planificación).
	Select bool `json:"marca,omitempty"`
	// New es el formulario «Añadir aquí» de cada columna; nil si quien mira no puede añadir.
	New *BoardNew `json:"nuevo,omitempty"`
}

// IssueBoardVM es el dato de la página del tablero.
type IssueBoardVM struct {
	vbase.Page
	Perms  vbase.IssuePerms
	Data   BoardData
	Q      issues.Query
	QText  string
	Mode   string
	Group  string
	Groups []string
	Base   string
	Capped bool

	OpenTotal      int
	MilestoneCount int
}

// MilestonesVM es el dato de la página de hitos.
type MilestonesVM struct {
	vbase.Page
	Perms      vbase.IssuePerms
	Milestones []issues.Milestone
	Edit       *issues.Milestone
	Draft      *issues.MilestoneInput // lo escrito en un envío que no pasó
	Seen       *[2]string             // tras un envío que no pasó, el título y la descripción sobre los que se escribió
	Now        time.Time
	Base       string
	OpenTotal  int
}
