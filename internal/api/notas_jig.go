package api

// Las observaciones de `jig note @N` van en la ficha de jig (post_notes), sin reescribir el cambio. No se publica la persona
// que jig guarde de cada una: su id puede ser un correo.

import (
	"encoding/json"
	"time"
)

type jigNoteJSON struct {
	ID        string     `json:"id,omitempty"`
	Kind      string     `json:"kind"` // info | review-ok | review-concern
	Agent     string     `json:"agent,omitempty"`
	Text      string     `json:"text"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	Resolved  bool       `json:"resolved"` // una review-concern que alguien cerró
}

// jigNotes lee las notas de la ficha; la que no se entiende o no tiene texto se salta.
func jigNotes(raw []json.RawMessage) []jigNoteJSON {
	var out []jigNoteJSON
	for _, r := range raw {
		var n struct {
			ID       any             `json:"id"`
			Kind     string          `json:"kind"`
			Agent    string          `json:"agent"`
			Text     string          `json:"text"`
			TimeMs   int64           `json:"time_unix_ms"`
			ClosedBy json.RawMessage `json:"closed_by"`
		}
		if json.Unmarshal(r, &n) != nil || n.Text == "" {
			continue
		}
		j := jigNoteJSON{Kind: n.Kind, Agent: n.Agent, Text: n.Text, Resolved: len(n.ClosedBy) > 0 && string(n.ClosedBy) != "null"}
		if id, ok := n.ID.(string); ok {
			j.ID = id
		}
		if n.TimeMs > 0 {
			t := time.UnixMilli(n.TimeMs).UTC()
			j.CreatedAt = &t
		}
		out = append(out, j)
	}
	return out
}
