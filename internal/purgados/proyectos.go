package purgados

import (
	"time"

	"github.com/google/uuid"
)

// Un proyecto borrado del todo se reconoce solo por sus identificadores, nunca por el nombre: otro creado después con el mismo
// nombre tiene otros. A diferencia del resto de la lista, el que vuelve no se elimina al arrancar: queda cerrado hasta que quien
// administra lo confirma (web/borrados_restaurados.go). Se mira en cada arranque, no solo con líneas nuevas para la base.

// GoneProject es lo último que la lista dice de un proyecto borrado.
type GoneProject struct {
	Project uuid.UUID // el de jighub
	JigID   string    // el de jig; «» si no se sabía
	At      time.Time // cuándo se borró
	KeptBy  string    // quién pidió al restaurar que no se volviera a borrar; «»: sigue borrado
}

// Projects junta las líneas de cada proyecto, en el orden en que aparecen. Salvarlo deja sin efecto el borrado que dice y los
// anteriores; uno posterior vuelve a mandar.
func Projects(entries []Entry) []GoneProject {
	var out []GoneProject
	at := map[uuid.UUID]int{}
	for _, e := range entries {
		if e.Kind != ProjectGone {
			continue
		}
		i, ok := at[e.Project]
		if !ok {
			i = len(out)
			at[e.Project] = i
			out = append(out, GoneProject{Project: e.Project})
		}
		if e.At.After(out[i].At) {
			out[i].At = e.At
		}
		if e.JigID != "" {
			out[i].JigID = e.JigID
		}
	}
	for _, e := range entries {
		if i, ok := at[e.Project]; ok && e.Kind == ProjectKept && !out[i].At.After(e.From) {
			out[i].KeptBy = e.By
		}
	}
	return out
}
