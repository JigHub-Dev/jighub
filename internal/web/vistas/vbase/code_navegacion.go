package vbase

import (
	"jighub/internal/blame"
	"strconv"
	"strings"
)

// ArbolNodo es una entrada del árbol lateral.
type ArbolNodo struct {
	Name    string
	Path    string
	Href    string
	URL     string // fragmento con sus hijos (solo carpetas)
	Dir     bool
	Symlink bool
	Current bool
	Open    bool
	Nivel   *ArbolNivel // sus hijos, si la carpeta viene abierta de servidor
}

// ArbolNivel son las entradas de una carpeta.
type ArbolNivel struct {
	Nodes    []ArbolNodo
	More     int    // entradas que no se pintan
	MoreHref string // la carpeta, para ver todas
	Missing  string // la carpeta ya no existe en este @N
}

// ArbolVM es el árbol lateral de una página de carpeta o de archivo.
type ArbolVM struct {
	Base    string
	Src     string // identidad del panel: si no cambia entre páginas, la navegación no lo toca (morph.js)
	Current string // ruta que se mira
	Root    ArbolNivel
}

// arbolURL es la dirección del fragmento con las entradas de una carpeta.
func (l CodeLinks) ArbolURL(rel string) string {
	return l.Base + "/arbol-lateral/" + l.At() + EscPath(rel)
}

// priorTouch es un toque de la ruta del archivo en el índice (de los más nuevos a los más viejos).
type PriorTouch struct {
	Tx uint64
	Op string
}

// existedBefore dice si el archivo existía con esta ruta justo antes de que el @N tx lo cambiara: su último toque anterior no es
// un borrado. Si no hay toques anteriores solo se asume que existía cuando la historia leída llegó al tope (pudo recortarse).
func ExistedBefore(hist []PriorTouch, tx uint64, truncated bool) bool {
	for _, h := range hist {
		if h.Tx < tx {
			return h.Op != "delete"
		}
	}
	return truncated
}

// maxHistArchivo es lo que fillAuthor lee de la historia de un archivo.
const MaxHistArchivo = 1000

// fillPrior pone en cada línea de la autoría el enlace a ver el archivo en el @N anterior al cambio de su bloque, o el motivo por el
// que no lo hay. La línea del ancla es la primera del bloque tal como está hoy: puede haberse movido en @N-1.
func (vm *FileVM) FillPrior(res blame.Result) {
	truncated := len(vm.Hist) >= MaxHistArchivo
	renamed := len(res.RenamedFrom) > 0
	for i := 0; i < len(vm.Blame); {
		j := i
		for j < len(vm.Blame) && sameBlock(vm.Blame[j], vm.Blame[i]) {
			j++
		}
		tx := vm.Blame[i].Tx
		href, why := "", ""
		if by := vm.Blame[i].MovedBy; by > 1 { // lo anterior a mover: el sitio de donde salió
			href = vm.L.CodeAt(by-1).File(vm.Blame[i].MovedFrom) + "#L" + strconv.Itoa(vm.Blame[i].MovedLine)
		} else if tx > 1 && ExistedBefore(vm.Hist, tx, truncated) {
			href = vm.L.CodeAt(tx-1).File(vm.Path) + "#L" + strconv.Itoa(i+1)
		} else if renamed {
			why = "Con esta ruta el archivo no existía antes de este cambio: antes se llamaba distinto."
		} else {
			why = "Este cambio creó el archivo: antes no hay autoría que ver."
		}
		for k := i; k < j; k++ {
			vm.Blame[k].Prior, vm.Blame[k].NoPrior = href, why
		}
		i = j
	}
}

// Title es el texto largo de la insignia: qué zona, qué patrones y quién decide.
func (n ZoneNote) Title(dir bool) string {
	t := "Zona protegida «" + n.Name() + "»"
	if len(n.Zones) > 1 {
		t = "Zonas protegidas «" + n.Name() + "»"
	}
	if len(n.Rules) > 0 {
		t += " (patrones: " + strings.Join(n.Rules, ", ") + ")"
	}
	cosa := "esta ruta"
	if dir {
		cosa = "algo dentro de esta carpeta"
	}
	return t + ". Un cambio que toque " + cosa + " espera a una persona con permiso para aprobar en el proyecto. Según la política de zonas vigente."
}
