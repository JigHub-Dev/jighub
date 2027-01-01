package vcodigo

import (
	"context"
	"strings"
	"time"

	"jighub/internal/autoria"
	"jighub/internal/escritura"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// HistRow es una fila de la historia de un archivo o carpeta.
type HistRow struct {
	Tx        uint64
	Op        string
	Agent     string
	Motive    string
	Task      string
	At        time.Time
	State     vbase.TxState
	Files     int    // en una carpeta: cuántos archivos suyos tocó
	Size      int64  // en un archivo: tamaño tras el cambio
	Prev      uint64 // @N anterior que tocó la ruta (0 si es el primero); sirve para comparar
	RevertOf  uint64
	Git       string // confirmación Git del espejo (abreviada), vacía si todavía no la exportó
	Human     string // la persona detrás del cambio, como la declaró jig
	Aparte    string // como en vbase.TrunkRow
	GitAuthor string // como en vbase.TrunkRow
	// RenamedFrom: cómo se llamaba el archivo antes de este cambio, si lo renombró.
	RenamedFrom string
}

// CodeHistoryVM es el dato de la historia de una ruta.
type CodeHistoryVM struct {
	vbase.Page
	L       vbase.CodeLinks
	Path    string
	IsDir   bool
	Rows    []HistRow
	De      map[uint64]vbase.DeLaPropuesta // por @N: de qué propuesta viene, como en vbase.TrunkRow
	NextTo  uint64
	Total   int // filas leídas (para el encabezado)
	Pending bool
	Note    string // lo que no se pudo leer (en otro tronco, la historia de una carpeta); sustituye a la lista
	// NoteHref: la misma historia en principal, cuando Note dice que solo se lee allí.
	NoteHref string
	// CanRestore: quien mira puede dejar el archivo como estaba en una versión de la lista (code_restaurar.go).
	CanRestore bool
	Filter     HistFilter
	// Zoom: la historia del proyecto por niveles, en vez de la lista (zoom.templ). Zoomable: la lista ofrece volver a ella.
	Zoom     *ZoomVM
	Zoomable bool
	// Marked es la versión «hasta» que se eligió en una página más nueva y se trae para compararla con una de esta.
	Marked uint64
	Latest uint64 // en un archivo, el último @N que lo tocó aunque los filtros no lo enseñen
	// CanWatch: quien mira es una persona y la ruta es de principal; Watching, que ya la sigue (avisos_ruta.go).
	CanWatch, Watching bool
	// Authors: quién hizo más cambios en la ruta (principal, sin filtros).
	Authors []autoria.PathAuthor
	// Busy: quién la está cambiando sin haber entrado (principal, sin filtros, solo miembros).
	Busy []autoria.BusyPath
	// Former: cómo se llamaba antes el archivo (principal, sin filtros).
	Former []autoria.Rename
	// MovedTo: adónde se movió el archivo que ya no está en esta ruta, y en qué @N.
	MovedTo string
	MovedIn uint64
	// Together: lo que suele cambiar junto con el archivo (principal, desde la punta y sin filtros).
	Together []TogetherVM
	// Touched: en una carpeta de principal, los primeros archivos de ella que tocó cada @N de la lista.
	Touched map[uint64]autoria.Touched
}

// seenAgents y seenPeople son los agentes y las personas de las filas, sin repetir.
func (vm CodeHistoryVM) seenAgents() []string {
	return vm.Seen(func(r HistRow) string { return r.Agent })
}

func (vm CodeHistoryVM) seenPeople() []string {
	return vm.Seen(func(r HistRow) string { return r.Human })
}

func (vm CodeHistoryVM) Seen(name func(HistRow) string) (out []string) {
	done := map[string]bool{"": true}
	for _, r := range vm.Rows {
		if n := name(r); !done[n] {
			done[n] = true
			out = append(out, n)
		}
	}
	return out
}

// pickable dice si la lista deja marcar dos versiones para compararlas: la historia de un archivo o de una carpeta con al menos dos a la vista.
func (vm CodeHistoryVM) pickable() bool {
	// En una página de cambios antiguos basta con una fila: la otra versión puede ser la de ahora.
	return vm.Path != "" && (len(vm.Rows) > 1 || len(vm.Rows) == 1 && !vm.L.AtTip)
}

// restorable dice si la fila i ofrece restaurar: un archivo o una carpeta como en ese @N, que no sea ya lo de la punta.
func (vm CodeHistoryVM) restorable(row HistRow) bool {
	return vm.CanRestore && row.Op != "delete" && !(vm.L.AtTip && row.Tx == vm.Latest)
}

// restoreLink abre la restauración de esa fila. En otro tronco lo que se hace es traer su versión a principal.
func (vm CodeHistoryVM) restoreLink(tx uint64) string {
	if vm.L.Trunk != "" {
		return restoreFromHref(vm.L.Base, vm.L.Trunk, vm.Path, tx)
	}
	return RestoreHref(vm.L.Base, vm.Path, tx)
}

func (vm CodeHistoryVM) restoreText(ctx context.Context) string {
	if vm.L.Trunk != "" {
		return textos.CodigoVerTraerPrincipal.T(ctx)
	}
	return textos.ComunRestaurar.T(ctx)
}

// folderFromHref trae a principal la carpeta como está en el tronco que se mira, en el @N de la página; "" si no toca.
func (vm CodeHistoryVM) folderFromHref() string {
	if !vm.CanRestore || !vm.IsDir || vm.L.Trunk == "" || vm.L.Tx == 0 {
		return ""
	}
	return restoreFromHref(vm.L.Base, vm.L.Trunk, vm.Path, vm.L.Tx)
}

func (vm CodeHistoryVM) restoreLabel(ctx context.Context, tx uint64) string {
	if vm.L.Trunk != "" {
		return textos.CodigoVerTraerVersion.T(ctx, escritura.Point(vm.L.Trunk, tx))
	}
	if vm.IsDir {
		return textos.CodigoVerRestaurarCarpeta.T(ctx, vbase.At(tx))
	}
	return textos.CodigoVerRestaurarVersion.T(ctx, vbase.At(tx))
}

// defaultFrom es la fila que viene marcada como «desde»: la segunda, o la primera si el «hasta» viene de otra página.
func (vm CodeHistoryVM) defaultFrom() int {
	if vm.Marked > 0 {
		return 0
	}
	return 1
}

// searchOlder es la dirección a la que se envía el formulario de comparar para seguir buscando más atrás (la consulta la
// ponen sus campos).
func (vm CodeHistoryVM) searchOlder() string {
	href, _, _ := strings.Cut(vm.unfilteredHref(), "?")
	return href
}

// filterFields son los filtros puestos como campos de ese formulario; /comparar no los mira.
func (vm CodeHistoryVM) filterFields() (out [][2]string) {
	f := vm.Filter
	for _, kv := range [][2]string{{"agente", f.Agente}, {"persona", f.Persona}, {"desde", f.Desde}, {"hasta_dia", f.HastaDia}} {
		if kv[1] != "" {
			out = append(out, kv)
		}
	}
	return out
}

// none: se buscó una ruta que ningún cambio tocó; no hay archivo ni carpeta que ofrecer.
func (vm CodeHistoryVM) None() bool {
	return vm.Path != "" && len(vm.Rows) == 0 && vm.Note == "" && !vm.Pending && !vm.Filter.Active()
}

// ComparePickVM es /comparar sin un rango todavía: los dos campos, para elegirlo.
type ComparePickVM struct {
	vbase.Page
	Base  string
	De, A string
	Path  string
	Error string
}

// CompareVM es el dato de la página de un rango @A..@B.
type CompareVM struct {
	// IsDir: la ruta comparada es una carpeta.
	IsDir bool
	vbase.Page
	Base       string
	A, B       uint64
	Path       string
	Swapped    bool
	Added      int
	Removed    int
	NFiles     int
	Changes    []vbase.TrunkRow
	NChanges   int64
	MoreHidden int64
	// PathsPending: se pidió una ruta y el índice de rutas no llega a B, así que no hay lista de cambios que mostrar.
	PathsPending bool
	Src          string
	Why          string     // plantilla del motivo por línea (motivo.json)
	Analysis     string     // de dónde salen las líneas marcadas por análisis (analisis_diff.go); vacío: no hay
	Zones        RangeZones // zonas protegidas que tocan los archivos de la comparación (code_zonas_rango.go)
	// Poll: jig todavía está contando el rango; la cabecera lo vuelve a pedir ahí y las cifras y las zonas llegan luego.
	Poll string
}

func EscQuery(s string) string {
	return strings.NewReplacer("%", "%25", "&", "%26", "#", "%23", "+", "%2B", " ", "%20", "?", "%3F").Replace(s)
}

// formerHistoryHref es la historia del nombre de antes, hasta justo antes del renombre.
func formerHistoryHref(base string, n autoria.Rename) string {
	return base + "/historia/" + vbase.EscPath(n.From) + "?hasta=" + vbase.Qs(vbase.At(n.Tx-1))
}

// TogetherVM es un archivo que suele cambiar junto con el que se mira.
type TogetherVM struct {
	Path, Href string
	Times      string
}
