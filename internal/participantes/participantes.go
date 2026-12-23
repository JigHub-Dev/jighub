// Package participantes dice quién está en una conversación: quien la abrió, quien escribió en ella y, en una propuesta, quien
// dio un veredicto. Quién puede leerla lo comprueba quien llama.
package participantes

import (
	"context"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Max es cuántos comentaristas se miran.
const Max = 200

// Participant es una persona o un agente de la conversación.
type Participant struct {
	Name     string
	Agent    bool
	Author   bool // la abrió
	Reviewed bool // dio un veredicto
	Comments int
}

// Service lee los participantes.
type Service struct{ q store.Querier }

// New arma el servicio.
func New(q store.Querier) *Service { return &Service{q: q} }

// List devuelve primero a quien abrió la conversación, luego a quien comentó por orden de llegada y al final a quien solo dio un
// veredicto. Cada cuenta sale una vez.
func (s *Service) List(ctx context.Context, sub conv.Subject) ([]Participant, error) {
	openers, err := s.q.ListConvOpeners(ctx, store.ListConvOpenersParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListConvCommenters(ctx, store.ListConvCommentersParams{ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, MaxRows: Max})
	if err != nil {
		return nil, err
	}
	out := []Participant{}
	at := map[string]int{}
	find := func(kind, name string) *Participant {
		if name == "" || kind == "system" {
			return nil
		}
		key := kind + "/" + strings.ToLower(name)
		i, seen := at[key]
		if !seen {
			i = len(out)
			at[key] = i
			out = append(out, Participant{Name: name, Agent: kind == "agent"})
		}
		return &out[i]
	}
	for _, o := range openers {
		if !o.Reviewed {
			if p := find(o.AuthorKind, o.AuthorName); p != nil {
				p.Author = true
			}
		}
	}
	for _, r := range rows {
		if p := find(r.AuthorKind, r.AuthorName); p != nil {
			p.Comments += int(r.Comments)
		}
	}
	for _, o := range openers {
		if o.Reviewed {
			if p := find(o.AuthorKind, o.AuthorName); p != nil {
				p.Reviewed = true
			}
		}
	}
	return out, nil
}
