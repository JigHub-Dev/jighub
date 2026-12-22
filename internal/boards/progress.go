package boards

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// Progress es el avance de un grupo de ítems: cuántos issues hay y cuántos están cerrados. Un borrador cuenta como abierto.
type Progress struct {
	Key    string // id de la opción o de la iteración; vacío es «sin valor»
	Title  string
	Color  string
	Start  time.Time // solo en una iteración
	End    time.Time
	Total  int
	Closed int
}

// Percent es el porcentaje de cerrados.
func (p Progress) Percent() int {
	if p.Total == 0 {
		return 0
	}
	return p.Closed * 100 / p.Total
}

// Totals cuenta los ítems y los cerrados.
func Totals(items []Item) (total, closed int) {
	for _, it := range items {
		total++
		if !it.Open() {
			closed++
		}
	}
	return total, closed
}

// ProgressOf da el avance de cada opción o iteración de un campo de selección o iteración, con una última fila «sin valor»
// si hay ítems que no lo tienen. Cuenta solo los ítems que se le pasan (los que el filtro deja y quien mira puede leer).
func (d *Data) ProgressOf(f Field, items []Item) []Progress {
	var out []Progress
	idx := map[uuid.UUID]int{}
	switch f.Kind {
	case KindSelect:
		for _, o := range f.Options {
			idx[o.ID] = len(out)
			out = append(out, Progress{Key: o.ID.String(), Title: o.Name, Color: o.Color})
		}
	case KindIteration:
		for _, i := range f.Iterations {
			idx[i.ID] = len(out)
			out = append(out, Progress{Key: i.ID.String(), Title: i.Title, Start: i.Start, End: i.End()})
		}
	default:
		return nil
	}
	none := Progress{Title: "Sin " + strings.ToLower(f.Name)}
	for _, it := range items {
		var id uuid.UUID
		if v, ok := it.Values[f.ID]; ok {
			if f.Kind == KindSelect {
				id = v.OptionID
			} else {
				id = v.IterationID
			}
		}
		p := &none
		if i, ok := idx[id]; ok {
			p = &out[i]
		}
		p.Total++
		if !it.Open() {
			p.Closed++
		}
	}
	if none.Total > 0 {
		out = append(out, none)
	}
	return out
}
