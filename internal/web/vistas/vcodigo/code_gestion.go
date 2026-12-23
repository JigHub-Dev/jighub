package vcodigo

import (
	"crypto/sha256"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"path"
	"strings"
	"time"
)

// Los topes de cada caso son los de la subida (uploadLimits, que sale de lo que anuncia jigd). Aquí solo hasta dónde se recorre una
// carpeta y cuánto se mueve como mucho, porque lo que se mueve pasa por memoria. Eliminar un archivo es una entrada; moverlo, dos.
const (
	WebLandMaxEntries = jigd.UploadFiles
	GestionMoveMax    = 32 << 20
	GestionListMax    = 50 // rutas que se enseñan en una lista
	GestionReads      = 8  // lecturas a jig a la vez
	GestionReadTime   = 20 * time.Second
)

// gestionFile es un archivo de lo que se mueve, se duplica o se elimina.
type GestionFile struct {
	Path string
	Hash string
	Size int64
	Exec bool
}

// movedTo es la ruta nueva de un archivo cuando orig pasa a ser dest.
func MovedTo(file, orig, dest string) string { return dest + strings.TrimPrefix(file, orig) }

type GestionForm struct {
	Base                             uint64
	Stamp, Orig, Dest, Motive, Notes string
	Mass                             bool // confirma el borrado masivo que jig frenó
	Copy                             bool // duplicar: lo dice la ruta de la página, no el formulario
	Chmod, Exec                      bool // cambiar el permiso de ejecución, y cómo quedaría (sale de lo que hay)
}

// fits dice si el formulario se puede volver a pintar: toda página de error repite lo escrito, y el cuerpo admite
// megas. Una huella que no mide lo que una huella se descarta.
func (f *GestionForm) Fits() bool {
	if len(f.Stamp) != sha256.Size*2 {
		f.Stamp = ""
	}
	return len(f.Orig)+len(f.Dest)+len(f.Motive)+len(f.Notes) <= EditFieldsMax
}

// GestionConflict es lo que cambió entre lo que se enseñó (@Base) y la punta (@Tip).
type GestionConflict struct {
	Base, Tip               uint64
	Added, Changed, Removed []string
}

// GestionMass es el freno de borrado masivo de jig.
type GestionMass struct {
	Lost, Total int
}

func (m *GestionMass) Error() string { return "jig frenó un borrado masivo" }

// GestionVM es la página de renombrar, mover o eliminar.
type GestionVM struct {
	vbase.Page
	RefBase string
	Move    bool // hay ruta nueva: mover o duplicar
	Copy    bool // duplicar: el original se queda
	Chmod   bool // cambiar el permiso de ejecución de un archivo
	Exec    bool // el archivo es ejecutable ahora
	Direct  bool
	Limits  UploadLimits // los mismos que los de una subida
	Dir     bool
	Tip     uint64
	Form    GestionForm
	Count   int
	Size    int64
	Paths   []string // los primeros archivos de una carpeta
	More    int
	// «Ver qué cambia»: cómo quedaría cada ruta, con todo comprobado y sin escribir nada.
	Preview     []GestionPaso
	PreviewMore int
	Blocked     string // por qué la web no puede hacerlo
	Alert       string
	Zone        *vbase.ZoneNote
	ZoneUnsure  string // no se pudo saber de alguna ruta: se trata como si hubiera zona
	Config      bool   // toca jig.toml
	// Lo que gestionRender pregunta por zonas (gestionFill): solo cuando hay página que pintar, no al guardar.
	ZoneProject store.Project `json:"-"`
	ZonePaths   []string      `json:"-"`
	ZoneUnread  bool          `json:"-"` // la carpeta es tan grande que no se recorrió
	Conflict    *GestionConflict
	Mass        *GestionMass
	Gone        bool // ya no está en el tronco
	CancelHref  string
}

// GestionPaso es un archivo antes y después.
type GestionPaso struct{ From, To string }

// ArrowWord es lo que se lee en la vista previa entre la ruta de antes y la nueva.
func (vm GestionVM) ArrowWord() string {
	if vm.Copy {
		return "se copia en"
	}
	return "pasa a"
}

// Mode es el permiso como se dice en pantalla.
func (GestionVM) Mode(exec bool) string {
	if exec {
		return "ejecutable (100755)"
	}
	return "no ejecutable (100644)"
}

func (vm GestionVM) Action() string {
	if vm.Chmod {
		return vm.RefBase + "/permiso"
	}
	if vm.Copy {
		return vm.RefBase + "/duplicar"
	}
	if vm.Move {
		return vm.RefBase + "/mover"
	}
	return vm.RefBase + "/eliminar"
}

func (vm GestionVM) Heading() string {
	name := path.Base(vm.Form.Orig)
	if vm.Dir {
		name = "la carpeta " + name
	}
	if vm.Chmod {
		return "Permiso de ejecución de " + name
	}
	if vm.Copy {
		return "Duplicar " + name
	}
	if vm.Move {
		return "Renombrar o mover " + name
	}
	return "Eliminar " + name
}

func (vm GestionVM) Intro() string {
	switch {
	case vm.Direct && vm.Chmod:
		return "Entra al tronco como un cambio nuevo a nombre de tu cuenta. El contenido no cambia, solo el permiso."
	case vm.Direct && vm.Copy:
		return "La copia entra al tronco como un cambio nuevo a nombre de tu cuenta. El original no se toca."
	case vm.Direct && vm.Move:
		return "Entra al tronco como un cambio nuevo a nombre de tu cuenta. El contenido no cambia, solo la ruta."
	case vm.Direct:
		return "Entra al tronco como un cambio nuevo. Lo eliminado sigue en la historia: puedes verlo en un @N anterior."
	}
	return "Aquí no entras directo al tronco: se crea una propuesta que un miembro del proyecto tiene que unir."
}

func (vm GestionVM) Button() string {
	switch {
	case vm.Chmod && !vm.Direct:
		return "Proponer el cambio"
	case vm.Chmod && vm.Exec:
		return "Quitar el permiso"
	case vm.Chmod:
		return "Hacer ejecutable"
	case !vm.Direct && vm.Copy:
		return "Proponer la copia"
	case vm.Copy:
		return "Duplicar"
	case !vm.Direct && vm.Move:
		return "Proponer el cambio"
	case !vm.Direct:
		return "Proponer eliminarlo"
	case vm.Move:
		return "Renombrar o mover"
	case vm.Dir:
		return "Eliminar la carpeta"
	}
	return "Eliminar el archivo"
}

func (vm GestionVM) MotiveLabel() string {
	if vm.Direct {
		return "Motivo del cambio"
	}
	return "Título de la propuesta"
}

// Affected es el titular de la lista: cuántos archivos toca.
func (vm GestionVM) Affected() string {
	return "Toca " + vbase.Plural(vm.Count, "archivo", "archivos") + " (" + vbase.HumanSize(vm.Size) + ")"
}

func gestionVerb(rel, dest string) string {
	if ParentDir(rel) == ParentDir(dest) {
		return "Renombrar"
	}
	return "Mover"
}

// gestionWhat es la frase de la operación: la tarea que queda en jig.
func GestionWhat(rel, dest string, dir bool) string {
	name := rel
	if dir {
		name = "la carpeta " + rel
	}
	if dest == "" {
		return "Eliminar " + name
	}
	return gestionVerb(rel, dest) + " " + name + " a " + dest
}

// what es la frase de la operación del formulario: la tarea que queda en jig.
func (f GestionForm) What(dest string, dir bool) string {
	switch {
	case f.Chmod && f.Exec:
		return "Hacer ejecutable " + f.Orig
	case f.Chmod:
		return "Quitar el permiso de ejecución a " + f.Orig
	}
	if !f.Copy {
		return GestionWhat(f.Orig, dest, dir)
	}
	name := f.Orig
	if dir {
		name = "la carpeta " + name
	}
	return "Duplicar " + name + " en " + dest
}

// written es la ruta y el permiso con que queda un archivo que se escribe: en la ruta nueva o, al cambiar el permiso, en la suya.
func (f GestionForm) Written(file GestionFile, dest string) (string, bool) {
	if f.Chmod {
		return file.Path, f.Exec
	}
	return MovedTo(file.Path, f.Orig, dest), file.Exec
}

// NewFolderVM es la página de «Nueva carpeta». No escribe nada: jig no guarda carpetas vacías, así que pide la carpeta y su primer
// archivo y abre el editor.
type NewFolderVM struct {
	vbase.Page
	Dir        string // la carpeta donde se crea ("" es la raíz)
	Folder     string
	File       string
	Alert      string
	Action     string
	CancelHref string
}
