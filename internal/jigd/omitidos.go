package jigd

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"slices"
)

// Lo que el origen de un cambio declarado no publicó jig no lo manda vacío sino con un texto de relleno. Aquí se quita al
// decodificar: lo dice `omitted`, nunca el texto, así que un cambio de aquí con esas mismas palabras no se toca.

// Los rellenos que llegan a `blame` y `search`, que no traen `omitted`. El del motivo dice lo mismo que ListedMotive.
const (
	fillerMotive = "motivo no publicado" // idioma: no, lo que manda jig, se compara
	fillerTask   = "no publicado"        // idioma: no, lo que manda jig, se compara
)

// unmarshalResult decodifica el `result` de una respuesta.
func unmarshalResult(raw []byte, out any) error {
	if err := json.Unmarshal(raw, out); err != nil {
		return err
	}
	if bytes.Contains(raw, nulJSON) {
		cleanValue(reflect.ValueOf(out))
	}
	if d, ok := out.(interface{ dropOmitted() }); ok {
		d.dropOmitted()
	}
	return nil
}

func (r *Record) dropOmitted() {
	if !r.Declared() {
		return
	}
	if r.Omits(OmittedMotive) {
		r.Motive = ""
	}
	if r.Omits(OmittedTask) {
		r.Task = ""
	}
	if r.Omits(OmittedNotes) {
		r.HasNotes = false
	}
}

func (l *LogResult) dropOmitted() {
	for i := range l.Records {
		l.Records[i].dropOmitted()
	}
}

func (s *Show) dropOmitted() {
	s.Record.dropOmitted()
	if !s.Declared() {
		return
	}
	if s.Omits(OmittedMotive) {
		s.AgentSays.Motive = ""
	}
	if s.Omits(OmittedTask) {
		s.AgentSays.Task = ""
	}
	if s.Omits(OmittedNotes) {
		s.AgentSays.Notes = nil
	}
}

// recordAt es el registro de @tx, ya limpio; seen evita pedirlo dos veces.
func (c *Client) recordAt(ctx context.Context, project string, tx uint64, seen map[uint64]Record) (Record, error) {
	if r, ok := seen[tx]; ok {
		return r, nil
	}
	res, err := c.Log(ctx, project, tx, tx, 1)
	if err != nil {
		return Record{}, err
	}
	var r Record
	if len(res.Records) > 0 {
		r = res.Records[0]
	}
	seen[tx] = r
	return r, nil
}

// dropBlameFiller quita la tarea de relleno. El motivo de relleno se queda: es el aviso que se enseña.
func (c *Client) dropBlameFiller(ctx context.Context, project string, b *BlameResult) error {
	seen := map[uint64]Record{}
	for i := range b.Ranges {
		rg := &b.Ranges[i]
		if rg.Tx == nil || rg.Task != fillerTask {
			continue
		}
		r, err := c.recordAt(ctx, project, *rg.Tx, seen)
		if err != nil {
			return err
		}
		if r.Declared() && r.Omits(OmittedTask) {
			rg.Task = ""
		}
	}
	return nil
}

// dropSearchFiller quita la tarea de relleno de los cambios hallados y saca los que no publicaron motivo, tarea ni notas: jig
// solo pudo hallarlos por el relleno.
func (c *Client) dropSearchFiller(ctx context.Context, project string, s *SearchResult) error {
	seen := map[uint64]Record{}
	var failed error
	s.Changes = slices.DeleteFunc(s.Changes, func(h SearchChange) bool {
		if failed != nil || h.Motive != fillerMotive && h.Task != fillerTask {
			return false
		}
		r, err := c.recordAt(ctx, project, h.Tx, seen)
		if err != nil {
			failed = err
			return false
		}
		return r.Declared() && r.Motive == "" && r.Task == "" && !r.HasNotes
	})
	if failed != nil {
		return failed
	}
	for i := range s.Changes {
		h := &s.Changes[i]
		if r := seen[h.Tx]; h.Task == fillerTask && r.Declared() && r.Omits(OmittedTask) {
			h.Task = ""
		}
	}
	return nil
}
