package vbase

import (
	"context"
	"github.com/a-h/templ"
	"github.com/google/uuid"
	"jighub/internal/analysis"
	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/llevar"
	"jighub/internal/proposals"
	"jighub/internal/textos"
	"slices"
	"strings"
)

// PropRow es una fila de la lista.
type PropRow struct {
	P        proposals.Proposal
	Labels   []labels.Label
	Comments int
	Href     string
	Origin   *PropOrigin        // nil: no es entre proyectos
	Auto     bool               // tiene «Unir cuando pase» pedido; quién, solo en su página
	Cambio   int                // abierta y cambiada desde la versión en la que quien mira comentó (0: no)
	Mark     proposals.ListMark // cómo van sus comprobaciones (marcas_lista.go); "": nada que decir
	Review   string             // proposals.VerdictApprove o VerdictChanges, de quien puede unir ("": ninguno)
	Refs     templ.Component    // referencias automáticas del título, fuera de su enlace
}

// PropListVM es la lista de propuestas.
type PropListVM struct {
	Page
	Base            string
	Q               proposals.Query
	QText           string
	Res             proposals.Result
	Rows            []PropRow
	Labels          []labels.Label // las del proyecto, para los atajos
	AnyProposal     bool           // el proyecto tiene propuestas (aunque este filtro no devuelva ninguna)
	CanPropose      bool
	ProposeOff      bool // el proyecto cerró las propuestas de fuera para esta cuenta (interruptor o límite)
	CanLand         bool
	LoggedIn        bool
	OriginHref      string // «Proponer al original», si este proyecto es un derivado
	OriginName      string
	ContribHref     string                  // «Cómo contribuir»
	HasGuide        bool                    // el proyecto tiene CONTRIBUTING.md
	CanSet          bool                    // puede cambiar los ajustes del proyecto
	SettingsUnread  bool                    // no se pudieron leer: no se pintan los formularios
	Stale           proposals.StaleSettings // plazo de las propuestas sin movimiento
	RequireResolved bool                    // «Exigir conversaciones resueltas» antes de unir
	Review          proposals.ReviewSettings
	// OrgReview es lo que rige cuando la organización pide más que el proyecto.
	OrgReview    *proposals.ReviewSettings
	OrgResolved  bool   // la organización exige conversaciones resueltas y el proyecto no
	LabelRules   string // etiquetas automáticas por ruta, una regla por línea
	ReminderDays int    // recordar la revisión pendiente tras estos días quieta (0: apagado)
}

// PropFormVM es el formulario de una propuesta nueva o de una versión nueva.
type PropFormVM struct {
	Page
	Base   string
	Update *proposals.Proposal // no nil: es una versión nueva de esta propuesta
	Title  string
	Body   string
	Mode   string // parche | archivo | derivado
	Patch  string
	Files  [proposals.EditorSlots]PropFileSlot
	Tip    uint64
	BaseTx string
	Forks  []PropFork
	// CanDerive: sin ningún derivado, el servidor le dejaría crear uno; si no, no se ofrece.
	CanDerive bool
	Fork      string // id del derivado elegido
	On        string // número de la propuesta sobre la que se abre (encadenadas)
	From      string
	To        string
	Alert     string
	Note      string
	// Already es la propuesta que ya tienes abierta desde el derivado elegido: corregirla es subirle una versión (0: ninguna).
	Already int
	Quota   string
	Draft   bool // subir como borrador
	// TitleSeen es, al subir una versión, el título que traía el formulario: si no se tocó, no pisa el de ahora.
	TitleSeen string
	// BodySeen es lo mismo con la descripción: su huella (textHash).
	BodySeen string

	Guide        *GuideVM // la guía de contribución del proyecto, si la tiene
	Conduct      string   // enlace al código de conducta, si lo tiene
	Welcome      *Welcome // el saludo del proyecto, si es la primera vez
	ContribHref  string   // «Cómo contribuir»
	TemplatePath string   // la descripción vino precargada de esta plantilla del proyecto
	TemplateFrom string   // «organización/perfil» si esa plantilla es heredada
	// SecretPaths son las rutas que parecen traer una clave: subir pide marcar que no la llevan.
	SecretPaths []string

	Templates       []community.ProposalTemplate // las del proyecto, solo en una propuesta nueva
	TemplateSlug    string                       // la elegida
	TemplateNotice  string                       // por qué no se puso la que se pidió
	TemplateOffered string                       // su texto, cuando la descripción ya tenía otro

	NoSpace bool   // la cuenta puede tener espacio personal y no lo tiene (lacksSpace)
	Terms   string // versión de las condiciones que acepta quien lo crea; vacía si no hay
}

// PropFileSlot es un archivo del editor.
type PropFileSlot struct {
	Path    string
	Content string
	Delete  bool
	EOL     string // saltos que tenía el archivo (lf | crlf): el navegador manda siempre CRLF
}

// PropFork es un derivado desde el que se puede proponer.
type PropFork struct {
	ID       string
	Name     string
	OriginTx uint64
	Tip      uint64
	Trunks   []PropForkTrunk // los abiertos, aparte de `principal`
}

// askSecrets pone las casillas de lo que falta confirmar y devuelve el porqué. Las ya marcadas siguen: un parche se mira dos
// veces y perderlas haría pedirlas en bucle.
func (vm *PropFormVM) AskSecrets(ctx context.Context, paths, confirmed []string) string {
	vm.SecretPaths = append(slices.Clone(confirmed), paths...)
	slices.Sort(vm.SecretPaths)
	vm.SecretPaths = slices.Compact(vm.SecretPaths)
	return textos.RevisionPropuestasHayClaves.T(ctx, strings.Join(paths, ", "))
}

// PropVM es la página de una propuesta. CV lleva lo que comparten los paneles de conversación con la página de un cambio.
type PropVM struct {
	Welcome  *Welcome            // a quien la abrió, si es lo primero que hace en el proyecto
	Analysis string              // marcas de análisis de «Archivos» (analisis_propuesta.go); vacía si no hay o no se pueden ver
	Mine     string              // qué archivos de «Archivos» son de quien mira (mios.go)
	Follow   proposals.Following // lo que quien mira tiene con la propuesta (panel «Avisos»)
	Cierres  []issues.Cierre     // los `fixes` del texto, para quien puede unir
	CV       ChangeVM
	P        proposals.Proposal
	Tab      string
	Changes  []proposals.Change
	Revs     []proposals.Revision
	Checks   []proposals.Check
	Falta    proposals.ToMerge // lo que falta para unir (solo abiertas, en «resumen»)
	Alert    string
	Tip      uint64
	Origin   *PropOrigin // nil: no es entre proyectos
	Proyecto string      // dirección del proyecto, para enlazar sus cambios
	// Choques son los archivos por los que no se hizo lo que se acaba de pedir (unir o poner al día).
	Choques  []proposals.Clash
	SignedIn bool

	IsAuthor, CanMerge, CanClose, CanReopen, CanUpdate, CanApprove bool
	CanReady, CanDraft                                             bool         // marcarla lista para revisión / devolverla a borrador
	CanSpam                                                        bool         // cerrarla como spam: quien mantiene, y no es suya
	ReopenWhy                                                      string       // por qué quien la propuso no puede reabrirla
	SinProbar                                                      string       // por qué quien mira no puede aprobar las pruebas en una máquina ajena
	MergeWhy                                                       string       // por qué no se puede unir ahora
	Seen                                                           int          // la última versión cuyo diff se pintó en este navegador (0: ninguna)
	Desde                                                          *PropDesde   // cambió desde su revisión (desde.go)
	Compara                                                        *PropCompara // Archivos con solo lo que cambió desde ?desde=
	CanRebase                                                      bool         // el tronco avanzó desde su base
	Cadena                                                         proposals.Chain
	Moved                                                          *PropMoved // el original avanzó y choca: traerlo (nil: no se ofrece)
	// «Unir cuando pase»: Auto, está pedido (AutoBy, por quién; "" a quien no es miembro); AutoOffer, se puede pedir.
	Auto, AutoOffer, AutoCancel bool
	AutoBy                      string
	// Sus troncos de versión (propuestas_llevar.go); nil: no hay nada que enseñar.
	Backports   *llevar.BackportView
	CanBackport bool
	// Los veredictos (propuestas_veredictos.go). NoAuto: no dejan pedir la unión sola; PorRevision: MergeWhy es por ellos.
	Rev                 PropRevision
	NoAuto, PorRevision bool
	PideMotivo          []string // quienes pidieron cambios y «Unir» a mano pasa por encima con un motivo
	ActAs               *ActAsNotice
	Withdraw            string  // la aprobación que quien mira puede retirar (no se pinta)
	Salida              *Salida // unida: en qué versión y entornos está ya su cambio
	RevertHref          string  // unida: la página para revertir su cambio; vacío para quien no puede
	CanUndo             bool    // unida: se puede abrir otra propuesta que la deshaga
	// A quién se le pidió revisar; solo se carga para miembros, quien la propuso y a quien se le pidió.
	Reviewers []proposals.ReviewRequest
	CanAsk    bool
	// Owners son los responsables de CODEOWNERS a quien aún se le puede pedir (solo con CanAsk).
	Owners []proposals.SuggestedOwner
	// Authors son, además, quienes escribieron lo que cambia (solo con CanAsk).
	Authors []proposals.SuggestedAuthor
	Me      uuid.UUID
	// Overlaps son las otras abiertas que tocan los mismos archivos (proposals/coincidencias.go).
	Overlaps []proposals.Overlap
	// Responsables, como en un issue; People solo para quien puede asignar.
	Assignees []issues.Assignee
	People    []issues.Candidate
	// Estados de quienes salen en «Asignados» y «Revisión pedida», lo que quien mira puede ver.
	Estados   map[string]StatusVM
	CanAssign bool
	// Su hito; Milestones (los abiertos) solo para quien puede cambiarlo.
	Milestone  *issues.MilestoneRef
	Milestones []issues.Milestone
	// «Depende de #N» (propuesta_depende.go).
	Deps      proposals.Dependencies
	CanDepend bool
	// CanLandDeps: puede unir, así que puede quitar también las dependencias protegidas.
	CanLandDeps bool

	// AnalysisDigest resume los informes de la versión (analisis_propuesta.go); nil si no hay o no se pueden ver.
	AnalysisDigest *analysis.ProposalDigest
	// Tests son las pruebas enviadas sobre la versión (resultados_pruebas.go); nil si no hay o no se pueden ver.
	Tests *TestsVM
}

func (vm PropVM) Base() string { return vm.CV.Base }

// purged dice si de la versión actual solo queda la lista: la copia se borró (proposals.PurgeEntered).
func (vm PropVM) Purged() bool {
	return slices.ContainsFunc(vm.Changes, func(c proposals.Change) bool { return c.Purged })
}
