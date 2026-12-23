// Package issuefile es el formato con el que los issues de un proyecto salen de una instalación de jighub para entrar en otra
// (docs/ISSUES.md, «Exportar los issues a otra instalación»): un zip con un manifiesto y archivos JSONL, una línea por cosa. No
// sabe de bases de datos ni de permisos.
//
// Nada de lo que hay aquí identifica una cuenta: de una persona o un agente solo va el nombre y de qué tipo es. Quien lo lea no
// puede dar por hecho que un nombre es el de una cuenta suya.
package issuefile

import "time"

const (
	// Format y Version identifican el archivo. Un lector solo acepta la versión que conoce.
	Format  = "jighub-issues"
	Version = 1
)

// ImagesDir es la carpeta de las imágenes pegadas en los issues: una entrada `imagenes/<comentario>_<imagen>` por imagen, con
// los identificadores del origen. El comentario es el que la publicó (quién la ve depende de él) y los textos la nombran como
// `-/imagen/<imagen>`. Un archivo sin imágenes no lleva ninguna y es igual que los de antes; uno con imágenes no lo lee una
// instalación que no las conozca.
const ImagesDir = "imagenes/"

// FilesDir es la carpeta de los archivos copiados de otro sitio (un PDF, un zip): una entrada `archivos/<comentario>_<archivo>`
// por cada uno, como las imágenes, con el nombre de descarga en el comentario de la entrada del zip. Los textos los nombran
// `-/archivo/<archivo>`.
const FilesDir = "archivos/"

// maxNameBytes es lo más que ocupa el nombre de descarga de un archivo.
const maxNameBytes = 512

// Los archivos del zip. Fuera de las imágenes y los adjuntos no hay otros.
const (
	ManifestName   = "manifest.json"
	LabelsName     = "etiquetas.jsonl"
	MilestonesName = "hitos.jsonl"
	IssuesName     = "issues.jsonl"
	CommentsName   = "comentarios.jsonl"
	EventsName     = "eventos.jsonl"
	ChangesName    = "cambios.jsonl"
)

// Limits son los topes del archivo, los mismos al escribirlo que al leerlo: no se prepara uno que no se pueda importar.
type Limits struct {
	ArchiveBytes  int64 // el zip
	TotalBytes    int64 // todo lo que lleva, ya descomprimido
	LineBytes     int   // una línea de un JSONL
	ManifestBytes int
	Issues        int
	// Comments cuenta las descripciones, una por issue la traiga o no: al importar se le pone a la que falta, y el proyecto
	// tiene que poder volver a salir.
	Comments   int
	Events     int
	Labels     int
	Milestones int
	Changes    int
	Relations  int // etiquetas puestas, cambios enlazados y dependencias: cada clase, sumando todos los issues
	// Images son las imágenes que admite un archivo; ImageBytes, lo que pesa una como mucho (lo mismo que al subirla), e
	// ImagesBytes, todas juntas.
	Images      int
	ImageBytes  int64
	ImagesBytes int64
	// Lo mismo para los archivos adjuntos; FileBytes es el tope con el que se copian del origen (internal/issueimport).
	Files      int
	FileBytes  int64
	FilesBytes int64
}

// DefaultLimits deja pasar un proyecto grande de verdad. TotalBytes pasa del texto que admite un proyecto
// (accounts.ProjectText) con sitio para lo que rodea a cada línea: si no, uno lleno, o uno recién importado, no se podría sacar.
var DefaultLimits = Limits{
	ArchiveBytes: 256 << 20, TotalBytes: 1536 << 20, LineBytes: 1 << 20, ManifestBytes: 64 << 10,
	Issues: 50_000, Comments: 200_000, Events: 200_000, Labels: 1000, Milestones: 1000, Changes: 200_000, Relations: 200_000,
	Images: 2000, ImageBytes: 4 << 20, ImagesBytes: 200 << 20,
	Files: 1000, FileBytes: 25 << 20, FilesBytes: 200 << 20,
}

// Tally suma las relaciones de los issues. Cada una es una fila al importar, y el archivo entero tiene que entrar en su plazo.
type Tally struct{ labels, changes, blocks int }

// Add suma las de i y dice qué clase pasó de max.Relations; vacío si ninguna.
func (t *Tally) Add(i Issue, max Limits) string {
	t.labels, t.changes, t.blocks = t.labels+len(i.Labels), t.changes+len(i.Changes), t.blocks+len(i.BlockedBy)
	switch {
	case t.labels > max.Relations:
		return "etiquetas puestas"
	case t.changes > max.Relations:
		return "cambios enlazados"
	case t.blocks > max.Relations:
		return "dependencias"
	}
	return ""
}

// Manifest describe el archivo.
type Manifest struct {
	Format     string    `json:"formato"`
	Version    int       `json:"version"`
	CreatedAt  time.Time `json:"creado"`
	Source     Source    `json:"origen"`
	ExportedBy string    `json:"exportado_por"`
	// LastNumber es el último #N repartido en el origen (issues y propuestas): el destino sigue desde ahí.
	LastNumber int      `json:"ultimo_numero"`
	Counts     Counts   `json:"conteos"`
	Omitted    []string `json:"omitido"`
}

// Source es de qué proyecto de qué instalación salió.
type Source struct {
	URL     string `json:"url"`
	Org     string `json:"org"`
	Project string `json:"proyecto"`
}

// Counts son las líneas de cada JSONL.
type Counts struct {
	Issues     int `json:"issues"`
	Comments   int `json:"comentarios"`
	Events     int `json:"eventos"`
	Labels     int `json:"etiquetas"`
	Milestones int `json:"hitos"`
	Changes    int `json:"cambios"`
	Images     int `json:"imagenes,omitempty"`
	Files      int `json:"archivos,omitempty"`
}

// Actor es quien hizo algo: un nombre y su tipo (user, agent o system). No es una cuenta.
type Actor struct {
	Name string `json:"nombre"`
	Kind string `json:"tipo"`
}

// Label es una etiqueta del proyecto.
type Label struct {
	Name        string `json:"nombre"`
	Color       string `json:"color"`
	Description string `json:"descripcion,omitempty"`
}

// Milestone es un hito.
type Milestone struct {
	Title       string     `json:"titulo"`
	Description string     `json:"descripcion,omitempty"`
	DueOn       string     `json:"vence,omitempty"` // AAAA-MM-DD
	State       string     `json:"estado"`
	CreatedBy   string     `json:"creado_por"`
	CreatedAt   time.Time  `json:"creado"`
	ClosedAt    *time.Time `json:"cerrado,omitempty"`
}

// Issue es un issue sin su conversación, que va en CommentsName y EventsName.
type Issue struct {
	Number      int        `json:"numero"`
	Title       string     `json:"titulo"`
	Kind        string     `json:"tipo"`                 // la clase: issue, pregunta o idea
	Type        string     `json:"tipo_issue,omitempty"` // tipo de la organización, por nombre; los archivos de antes no lo traen
	State       string     `json:"estado"`
	CloseReason string     `json:"motivo_cierre,omitempty"`
	DuplicateOf int        `json:"duplicado_de,omitempty"`
	Status      string     `json:"columna"`
	Accepted    bool       `json:"aceptado,omitempty"`
	Author      Actor      `json:"autor"`
	Milestone   string     `json:"hito,omitempty"`
	Estimate    *int32     `json:"estimacion,omitempty"` // en puntos; los archivos de antes no la traen
	DueOn       string     `json:"vence,omitempty"`      // fecha límite AAAA-MM-DD
	Labels      []string   `json:"etiquetas,omitempty"`
	Assignees   []Actor    `json:"asignados,omitempty"`
	Locked      bool       `json:"bloqueado,omitempty"`
	LockReason  string     `json:"motivo_bloqueo,omitempty"`
	PinnedAt    *time.Time `json:"fijado,omitempty"`
	CreatedAt   time.Time  `json:"creado"`
	UpdatedAt   time.Time  `json:"actualizado"`
	ClosedAt    *time.Time `json:"cerrado,omitempty"`
	ClosedBy    string     `json:"cerrado_por,omitempty"`
	ClosedByTx  int64      `json:"cerrado_con,omitempty"` // @N de este proyecto
	Parent      int        `json:"padre,omitempty"`
	Position    int        `json:"orden,omitempty"` // puesto entre los sub-issues de su padre; sin él, por número
	BlockedBy   []int      `json:"bloqueado_por,omitempty"`
	Changes     []Link     `json:"cambios,omitempty"`
	// Moved: en el origen se transfirió a otro proyecto.
	Moved bool `json:"transferido,omitempty"`
}

// Link es un cambio del tronco del proyecto atado al issue.
type Link struct {
	Tx    int64  `json:"tx"`
	Rel   string `json:"relacion"`
	State string `json:"estado"`
}

// Comment es un comentario o la descripción (Role) de un issue. Van por issue y por orden de creación: la raíz de un hilo sale
// antes que sus respuestas. ID solo sirve dentro del archivo, para los hilos.
type Comment struct {
	ID         string     `json:"id"`
	Issue      int        `json:"issue"`
	Role       string     `json:"papel"`
	Thread     string     `json:"hilo,omitempty"`
	Author     *Actor     `json:"autor,omitempty"`
	Body       string     `json:"texto,omitempty"`
	CreatedAt  time.Time  `json:"creado"`
	EditedAt   *time.Time `json:"editado,omitempty"`
	Resolved   bool       `json:"resuelto,omitempty"`
	ResolvedBy string     `json:"resuelto_por,omitempty"`
	// Deleted es el hueco de una raíz borrada con respuestas: no lleva autor ni texto.
	Deleted bool `json:"borrado,omitempty"`
	// Hidden: oculto por moderación. Solo quien modera se lleva el texto.
	Hidden    *Hidden    `json:"oculto,omitempty"`
	Reactions []Reaction `json:"reacciones,omitempty"`
}

// Hidden marca un comentario oculto por moderación.
type Hidden struct {
	Reason string `json:"motivo,omitempty"`
}

// Reaction es una reacción con quién la puso (los primeros MaxReactionNames) y cuántos fueron.
type Reaction struct {
	Emoji string   `json:"emoji"`
	Count int      `json:"n"`
	Who   []string `json:"quienes,omitempty"`
}

// MaxReactionNames es cuántos nombres lleva como mucho cada reacción.
const MaxReactionNames = 100

// Event es una entrada de la línea de tiempo de un issue. Data solo lleva las claves que el exportador deja pasar.
type Event struct {
	Issue int            `json:"issue"`
	Kind  string         `json:"clase"`
	Actor Actor          `json:"actor"`
	At    time.Time      `json:"fecha"`
	Data  map[string]any `json:"datos,omitempty"`
}

// EventKeys son las clases de evento que viajan y las claves de sus datos. Una clase o una clave que no está aquí no sale al
// exportar ni entra al importar.
var EventKeys = map[string][]string{
	"closed":          {"reason", "of", "tx", "project"},
	"reopened":        {"tx", "revert", "closed_by", "project"},
	"assigned":        {"who", "kind"},
	"unassigned":      {"who", "kind"},
	"milestoned":      {"title"},
	"demilestoned":    {"title"},
	"renamed":         {"from", "to", "from_purged", "to_purged"},
	"retyped":         {"from", "to"},
	"due":             {"from", "to"},
	"accepted":        {"on"},
	"moved":           {"from", "to"},
	"locked":          {"reason"},
	"unlocked":        {"reason"},
	"pinned":          {},
	"unpinned":        {},
	"labeled":         {"label", "color"},
	"unlabeled":       {"label", "color"},
	"described":       {"first"},
	"sub_added":       {"rel", "n", "transfer"},
	"sub_removed":     {"rel", "n", "transfer"},
	"dep_added":       {"rel", "n", "transfer"},
	"dep_removed":     {"rel", "n", "transfer"},
	"unblocked":       {"by"},
	"subs_done":       {"by"},
	"dup_added":       {"n"},
	"dup_removed":     {"n"},
	"linked":          {"rel", "target"},
	"unlinked":        {"rel", "target"},
	"transferred_in":  {"project", "n", "released", "labels_lost", "milestone_lost"},
	"transferred_out": {"project", "n"},
}

// Change es la huella de un @N del tronco, para saber si el destino tiene el mismo código.
type Change struct {
	Tx   int64  `json:"tx"`
	Mark string `json:"huella"`
}
