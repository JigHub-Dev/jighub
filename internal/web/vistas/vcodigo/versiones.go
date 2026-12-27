package vcodigo

import (
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/releases"
	"jighub/internal/textos"
	"jighub/internal/trunks"
	"jighub/internal/web/vistas/vbase"
)

// RelRow es una versión en la lista.
type RelRow struct {
	R           releases.Release
	Assets      []releases.Asset
	Attachments []releases.Attachment
	Latest      bool // la última versión (publicada y no preliminar)
	// Changes y Tasks: cuántos cambios y tareas resume (R no trae el resumen).
	Changes, Tasks int
	Href           string
	Notes          string // HTML corto de las notas escritas
}

// RelListVM es la lista de versiones.
type RelListVM struct {
	vbase.Page
	Base    string
	Items   []RelRow
	CanLand bool
	Order   string // "nuevas" (por defecto) | "antiguas"
	// LatestUnread: no se pudo saber cuál es «la última».
	LatestUnread bool
	// Prev y Next llevan a las páginas vecinas; vacíos, no hay.
	Prev, Next string
}

// RelFormVM es el formulario de una versión nueva.
type RelFormVM struct {
	vbase.Page
	Base              string
	Tag, Title, Notes string
	Tx                string
	Pre               bool
	// Trunk es el tronco del que sale (vacío: principal) y Trunks los de versiones, los cerrados al final.
	Trunk            string
	Trunks           []jigd.TrunkInfo
	Alert            string
	Tip, Green, Full uint64
	PrevTag          string
	Tags             []string // las publicadas, más nuevas primero
	Since            string   // desde cuál generar las notas; vacío: la anterior
	Notice           string   // lo que dijo «Generar notas»
	// AutoNotes es la huella (textHash) del borrador que puso jighub en las notas, y AutoTx el @N hasta el que llega. Vacíos:
	// las notas son de quien escribe.
	AutoNotes, AutoTx string
	// AutoTag es el número que propuso jighub para la etiqueta, AutoTagFor hasta dónde contó y Next por qué (solo cuando se
	// acaba de calcular).
	AutoTag, AutoTagFor string
	Next                releases.NextVersion
	// CanAnnounce ofrece abrir la discusión al publicar y Announce es la casilla marcada (versiones_discusion.go).
	CanAnnounce, Announce bool
}

// trunkTip es la punta de un tronco de versión de los que ofrece el formulario (0 si no está).
func (vm RelFormVM) TrunkTip(name string) uint64 {
	for _, t := range vm.Trunks {
		if t.Name == name {
			return t.Tip
		}
	}
	return 0
}

// RelVM es la página de una versión.
type RelVM struct {
	vbase.Page
	Base      string
	R         releases.Release
	NotesHTML string
	Procede   map[string]vbase.DeLaPropuesta // de qué propuesta viene cada cambio del resumen (SummaryCtx.De)
	// Autolinks son las referencias automáticas del proyecto, para el título.
	Autolinks []md.Autolink
	Assets    []releases.Asset
	Attach    []releases.Attachment
	Latest    bool
	// LatestUnread: no se pudo saber cuál es la última.
	LatestUnread bool

	// FilesUnread: no se pudieron leer los archivos o los adjuntos.
	FilesUnread bool

	LastBase  string // en la última versión, la dirección fija de sus archivos (versiones/ultima/descargar/)
	CanLand   bool
	CanChange bool   // título, notas y adjuntos
	Locked    string // el patrón que protege el nombre de una versión publicada, si a quien mira le impide cambiarla
	Alert     string
	Building  bool
	Marker    *trunks.Marker
	CodeHref  string
	DiffHref  string // comparar con la versión anterior (página de Versiones)
	Total     int
	Others    int       // cambios sin listar por el tope
	Edit      *RelDraft // lo escrito en las notas que no se guardó
	Older     []string  // versiones publicadas anteriores, desde las que generar las notas
	Social    RelSocial // reacciones y discusión (versiones_discusion.go)
	// Ready es la lista de antes de publicar, solo para quien puede hacerlo (versiones_antes.go).
	Ready releases.Readiness
}

// relDraft es lo de «Editar las notas»: lo que hay en los campos y lo que se le enseñó a la persona al abrirlos.
type RelDraft struct {
	Title, Notes string
	Pre          bool
	// Latest es la casilla de «la última»; SeenLatest, "1" o "0" (vacío: no se enseñó).
	Latest     bool
	SeenLatest string
	// SeenTitle y SeenNotes son huellas (textHash) y SeenPre es "1" o "0"; vacíos, manda quien guarda.
	SeenTitle, SeenNotes, SeenPre string
	Since, Notice                 string // «Generar notas»: desde cuál y lo que dijo
}

// changes son los campos que la persona cambió (nil: se queda lo guardado, también si otra lo cambió entretanto). clash nombra
// el que además cambió otra persona: ahí no se guarda nada.
func (d RelDraft) Changes(cur releases.Release) (title, notes *string, pre *bool, clash string) {
	if write, c := vbase.FieldChange(d.Title, d.SeenTitle, cur.Title); c {
		clash = textos.EntregaCVerElTitulo.En(idioma.ES)
	} else if write {
		title = &d.Title
	}
	if write, c := vbase.FieldChange(d.Notes, d.SeenNotes, cur.NotesMD); c {
		clash = textos.EntregaCVerLasNotas.En(idioma.ES)
	} else if write {
		notes = &d.Notes
	}
	if d.SeenPre == "" || d.Pre != (d.SeenPre == "1") {
		pre = &d.Pre
	}
	return title, notes, pre, clash
}

// editFields son los valores del formulario de las notas: lo escrito, si vuelve de un rechazo, o lo guardado.
func (vm RelVM) editFields() RelDraft {
	if vm.Edit != nil {
		return *vm.Edit
	}
	seenPre := "0"
	if vm.R.Prerelease {
		seenPre = "1"
	}
	seenLatest := "0"
	if vm.R.MarkedLatest {
		seenLatest = "1"
	}
	return RelDraft{Title: vm.R.Title, Notes: vm.R.NotesMD, Pre: vm.R.Prerelease, Latest: vm.R.MarkedLatest, SeenLatest: seenLatest,
		SeenTitle: vbase.TextHash(vm.R.Title), SeenNotes: vbase.TextHash(vm.R.NotesMD), SeenPre: seenPre}
}

// summaryOthers cuenta los cambios que el resumen no lista por el tope.
func SummaryOthers(sum releases.Summary) int {
	if !sum.Truncated {
		return 0
	}
	listed := 0
	for _, g := range sum.Tasks {
		listed += len(g.Items)
	}
	return sum.Total - listed
}

// RelCompareVM es la página de «comparar dos versiones».
type RelCompareVM struct {
	vbase.Page
	Base     string
	Choices  []releases.Release // más nuevas primero
	De, A    string             // etiquetas elegidas
	From, To *releases.Release  // de la más vieja a la más nueva, si hay comparación
	Swapped  bool
	Sum      releases.Summary
	Alert    string
	DiffHref string
	Procede  map[string]vbase.DeLaPropuesta // como en RelVM
}
