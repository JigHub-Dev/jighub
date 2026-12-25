package vtrabajo

import (
	"jighub/internal/boards"
	"jighub/internal/store"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"time"
)

// ColDef es una columna de la tabla: una integrada (Field nil) o un campo propio.
type ColDef struct {
	Key   string
	Label string
	Field *boards.Field
}

// RoadRow es una iteración del cronograma (o «sin iteración») con su avance.
type RoadRow struct {
	Title   string
	Start   time.Time
	End     time.Time
	Current bool
	Total   int
	Closed  int
}

// BoardVM es el dato de la página de un tablero con una vista elegida.
type BoardVM struct {
	vbase.Page
	Org  store.Organization
	Base string
	Data *boards.Data
	View boards.View
	Cfg  boards.ViewConfig
	// Dirty dice que la pantalla muestra algo que la vista guardada no tiene (se ofrece «Guardar en la vista»).
	Dirty bool
	Edit  bool
	Q     string
	// Mine dice que la pantalla muestra solo los ítems de quien mira («Mis ítems»); Me es su nombre. No se guarda en la vista.
	Mine bool
	Me   string
	// LastStatus es el último informe de estado, si lo hay (tableros_informes.go).
	LastStatus *boards.StatusUpdate

	Items  []boards.Item // los que pasan el filtro, ya ordenados
	Total  int
	Closed int
	Rest   int // filas de la tabla que aún no se pintan

	Cols    []ColDef // visibles, en orden
	AllCols []ColDef // todas las posibles, para el selector de columnas
	Groups  []boards.Group

	// Vista tablero.
	ColField *boards.Field
	Island   BoardData
	Fields   []boards.Field // campos de selección o iteración (para elegir columnas)

	// Cronograma: el avance por iteración, la línea de tiempo, los ítems por fecha y sin ella (topados) y los hitos.
	Road       []RoadRow
	More       string // «Mostrar más» de la tabla y del cronograma
	TL         boards.Timeline
	Slots      []boards.Slot
	Clashes    int // ítems cuyas fechas contradicen una dependencia
	SlotsAll   int // ítems con fecha antes del tope
	Undated    []boards.Slot
	UndatedAll int
	Miles      []boards.DueMilestone
	MilesAll   int
	StartField *boards.Field  // campo de fecha de inicio de cada ítem; nil si no se eligió
	DateField  *boards.Field  // campo de fecha (fin) de cada ítem; nil si no hay o se quitó
	DateFields []boards.Field // los campos de fecha del tablero
	Scale      string         // weeks | months

	Commentable []store.Project
	// AddFrom son los proyectos de los que se puede añadir por búsqueda (los que se leen y tienen issues).
	AddFrom []store.Project
	Now     time.Time

	// Reorder deja mover las filas de la tabla: se puede cambiar el tablero y la tabla está en el orden manual.
	Reorder bool

	// Bulk es la barra para cambiar varios ítems marcados; nil si no se puede marcar.
	Bulk *TbBulkVM

	// CanKeep dice que quien mira guarda vistas suyas en este tablero (boards.Access.CanKeepViews).
	CanKeep bool
}

// showValue es el valor de un campo propio escrito en palabras.
func ShowValue(f boards.Field, v boards.Value) string {
	switch f.Kind {
	case boards.KindText:
		return v.Text
	case boards.KindNumber:
		return strconv.FormatFloat(v.Number, 'f', -1, 64)
	case boards.KindDate:
		return ui.Fecha(v.Date)
	case boards.KindSelect:
		if o, ok := f.Option(v.OptionID); ok {
			return o.Name
		}
	case boards.KindIteration:
		if i, ok := f.Iteration(v.IterationID); ok {
			return i.Title
		}
	}
	return ""
}

func DayRange(a, b time.Time) string {
	m := func(t time.Time) string {
		return strconv.Itoa(t.Day()) + " " + []string{"ene", "feb", "mar", "abr", "may", "jun", "jul", "ago", "sep", "oct", "nov", "dic"}[t.Month()-1]
	}
	if a.Year() != b.Year() {
		return m(a) + " " + strconv.Itoa(a.Year()) + " – " + m(b) + " " + strconv.Itoa(b.Year())
	}
	return m(a) + " – " + m(b) + " " + strconv.Itoa(b.Year())
}

func ReasonText(r string) string {
	switch r {
	case "not_planned":
		return "no se hará"
	case "duplicate":
		return "duplicado"
	case "resolved":
		return "resuelto"
	}
	return ""
}

// markTitle es cómo se nombra un ítem en una fila de la línea de tiempo: «acuario#12 Título», o el título de un borrador.
func MarkTitle(it boards.Item) string {
	if it.Draft {
		return it.Title
	}
	return it.Ref() + " " + it.Title
}

// BoardSearchVM es el fragmento de resultados de «Añadir ítems».
type BoardSearchVM struct {
	Base    string
	Q       string
	Results []boards.Match
	OnBoard map[string]bool
}

// BoardSettingsVM es el dato de la página de ajustes del tablero.
type BoardSettingsVM struct {
	vbase.Page
	Org   store.Organization
	Base  string
	Data  *boards.Data
	Board boards.Board
	// SelectFields son los campos de selección (los únicos que una regla puede cambiar).
	SelectFields []boards.Field
	CanPublish   bool
	// Archived son los últimos issues archivados que quien mira puede leer.
	Archived []boards.Archived
}
