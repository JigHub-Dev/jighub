package purgados

// Un título no tiene fila propia: se reconoce por cuándo estuvo puesto, con los «renamed» de la línea de tiempo.

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// TitlePlaceholder queda donde estaba un título eliminado que en la base restaurada todavía era el vigente.
const TitlePlaceholder = "(título eliminado)" // idioma: no, se guarda en la base

// TitleEntries son las veces que title estuvo puesto en el issue o la propuesta number, abierto en opened, cuyo título es hoy
// current y cuyos «renamed» son events, en orden.
func TitleEntries(kind Kind, project uuid.UUID, number int, opened time.Time, current string, events []store.ConvEvent, title string) ([]Entry, error) {
	var out []Entry
	set := opened
	add := func(to time.Time) {
		out = append(out, Entry{At: now(), Kind: kind, Project: project, Number: int64(number), From: set, To: to})
	}
	for _, ev := range events {
		var data struct{ From, To string }
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return nil, err
		}
		if data.From == title {
			add(ev.CreatedAt.Time)
		}
		set = ev.CreatedAt.Time
	}
	if current == title {
		add(StillCurrent())
	}
	return out, nil
}

// TitleOf es el título que la entrada e dice que se eliminó, en una base donde los «renamed» son events y el título vigente es
// current; «» si aquí no está.
func TitleOf(e Entry, opened time.Time, current string, events []store.ConvEvent) (string, error) {
	set := opened
	for _, ev := range events {
		var data struct{ From, To string }
		if err := json.Unmarshal(ev.Data, &data); err != nil {
			return "", err
		}
		at := ev.CreatedAt.Time
		if at.Equal(e.To) && data.From != "" {
			return data.From, nil
		}
		if at.Equal(e.From) && data.To != "" {
			return data.To, nil
		}
		set = at
	}
	if !set.Before(e.From) && set.Before(e.To) && current != TitlePlaceholder {
		return current, nil
	}
	return "", nil
}
