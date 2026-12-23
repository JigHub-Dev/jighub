package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

// SuggestionItem es una sugerencia abierta de la lista.
type SuggestionItem struct {
	ID      string
	Rev     int
	Path    string
	Where   string // «ruta:12» o «ruta:10–14»
	By      string
	Href    string // su comentario
	Lines   []vbase.DiffLine
	Checked bool
	Block   int // cuál de los bloques del comentario
	Blocks  int // cuántos tiene: con más de uno son alternativas para las mismas líneas y entra como mucho una
}

// Value es lo que manda su casilla: cuál es, qué revisión del comentario se vio y, si no es el primero, qué bloque.
func (it SuggestionItem) Value() string {
	v := it.ID + ":" + strconv.Itoa(it.Rev)
	if it.Block > 0 {
		v += ":" + strconv.Itoa(it.Block)
	}
	return v
}

// SuggestionsVM es la página de aplicar varias.
type SuggestionsVM struct {
	vbase.Page
	Action  string
	Back    string // la propuesta o el cambio
	Version int    // la versión de la propuesta que se mira; 0 sobre un cambio
	Items   []SuggestionItem
	More    bool // hay hilos más antiguos que no se miraron
	Alert   string
	Blocked string // por qué aquí no se puede aplicar ahora («» si se puede)
	Zone    *vbase.ZoneNote
	Unsure  string
	Why     string // el motivo escrito, para no perderlo si no entra
	// SecretPaths parecen llevar una clave y piden casilla; Confirmed, las ya marcadas en un envío anterior.
	SecretPaths, Confirmed []string
}
