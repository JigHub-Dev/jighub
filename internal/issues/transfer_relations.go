package issues

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Relaciones de un issue transferido. Los sub-issues y las dependencias de un proyecto solo existen dentro de él, así que al
// transferir un issue se sueltan y quedan anotadas en la línea de tiempo de los dos lados. Una relación vuelve a valer en el
// destino cuando el otro issue también está allí: porque se transfirió antes (entonces se soltó, y su evento la recuerda) o
// porque alguien la anotó sobre un original ya transferido. Así, transferir de uno en uno un árbol entero lo reconstruye.

// Link es una relación vista desde el issue transferido: con el número N del proyecto de origen.
type Link struct {
	Rel string `json:"rel"` // parent (N es su padre) | child (N es su hijo) | blocked_by (N lo bloquea) | blocks (él bloquea a N)
	N   int    `json:"n"`
}

// mirror es la misma relación vista desde el otro issue.
var mirror = map[string]string{"parent": "child", "child": "parent", "blocked_by": "blocks", "blocks": "blocked_by"}

// moveRelations suelta las relaciones del original y rehace en el destino las que siguen siendo válidas, con las reglas de
// siempre (un solo padre, sin ciclos, hasta MaxDepth). Devuelve las que tenía y no se pudieron rehacer.
func (s *Service) moveRelations(ctx context.Context, from conv.Project, number int, to conv.Project, newNumber int, actor conv.Actor) ([]Link, error) {
	now, err := s.Relations(ctx, from, number)
	if err != nil {
		return nil, err
	}
	var current []Link
	if now.Parent != nil {
		current = append(current, Link{"parent", now.Parent.Number})
	}
	for _, r := range now.Children {
		current = append(current, Link{"child", r.Number})
	}
	for _, r := range now.BlockedBy {
		current = append(current, Link{"blocked_by", r.Number})
	}
	for _, r := range now.Blocking {
		current = append(current, Link{"blocks", r.Number})
	}
	past, err := s.releasedBefore(ctx, from, number) // antes de soltar: soltar anota eventos iguales
	if err != nil {
		return nil, err
	}
	if err := s.release(ctx, from, number, current, actor); err != nil {
		return nil, err
	}
	var lost []Link
	seen := map[Link]bool{}
	for i, l := range append(current, past...) { // las de ahora mandan sobre las viejas (un issue tiene un solo padre)
		if seen[l] || (i >= len(current) && l.Rel == "parent" && now.Parent != nil) { // otro padre ocupó su sitio
			continue
		}
		seen[l] = true
		done, err := s.relink(ctx, from, to, newNumber, actor, l)
		if err != nil {
			return nil, err
		}
		if !done && i < len(current) {
			lost = append(lost, l)
		}
	}
	// Las que tenía con issues de otros proyectos siguen con él (cross.go).
	return lost, s.moveCross(ctx, from, number, to, newNumber, actor)
}

// releasedBefore son las relaciones que el issue perdió porque el otro se transfirió.
func (s *Service) releasedBefore(ctx context.Context, p conv.Project, number int) ([]Link, error) {
	rows, err := s.q.ListEvents(ctx, store.ListEventsParams{ProjectID: p.ID, SubjectKind: "issue", SubjectKey: strconv.Itoa(number)})
	if err != nil {
		return nil, err
	}
	var out []Link
	for _, e := range rows {
		if e.Kind != "sub_removed" && e.Kind != "dep_removed" {
			continue
		}
		var d struct {
			Link
			Transfer bool `json:"transfer"`
		}
		if json.Unmarshal(e.Data, &d) == nil && d.Transfer && mirror[d.Rel] != "" && d.N > 0 {
			out = append(out, d.Link)
		}
	}
	return out, nil
}

// release quita las relaciones del original y lo anota en los dos issues con `transfer`.
func (s *Service) release(ctx context.Context, p conv.Project, number int, links []Link, actor conv.Actor) error {
	if len(links) == 0 {
		return nil
	}
	me, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	for _, l := range links {
		other, err := s.Get(ctx, p, l.N)
		if errors.Is(err, ErrNotFound) {
			continue
		} else if err != nil {
			return err
		}
		kind, removed := "sub_removed", int64(0)
		switch l.Rel {
		case "parent":
			removed, err = s.q.ClearIssueParent(ctx, me.ID)
		case "child":
			removed, err = s.q.ClearIssueParent(ctx, other.ID)
		case "blocked_by":
			kind = "dep_removed"
			removed, err = s.q.RemoveIssueBlock(ctx, store.RemoveIssueBlockParams{BlockerID: other.ID, BlockedID: me.ID})
		case "blocks":
			kind = "dep_removed"
			removed, err = s.q.RemoveIssueBlock(ctx, store.RemoveIssueBlockParams{BlockerID: me.ID, BlockedID: other.ID})
		}
		if err != nil {
			return err
		}
		if removed == 0 {
			continue
		}
		for _, side := range []struct {
			on, other int
			rel       string
		}{{number, l.N, l.Rel}, {l.N, number, mirror[l.Rel]}} {
			if err := s.q.TouchIssue(ctx, store.TouchIssueParams{ProjectID: p.ID, Number: int32(side.on)}); err != nil {
				return err
			}
			if err := s.conv.RecordEvent(ctx, Subject(p, side.on), actor, kind, map[string]any{"rel": side.rel, "n": side.other, "transfer": true}); err != nil {
				return err
			}
		}
	}
	return nil
}

// relink rehace una relación en el destino si el otro issue también está allí y las reglas la admiten.
func (s *Service) relink(ctx context.Context, from, to conv.Project, number int, actor conv.Actor, l Link) (bool, error) {
	mv, moved, err := s.MovedTo(ctx, from.ID, l.N)
	if err != nil || !moved || mv.ToProjectID != to.ID {
		return false, err
	}
	other := mv.ToNumber
	// Colgar no le quita el padre a quien ya tiene uno en el destino.
	child := 0
	switch l.Rel {
	case "parent":
		child = number
	case "child":
		child = other
	}
	if child != 0 {
		rel, err := s.Relations(ctx, to, child)
		if err != nil {
			return false, err
		}
		if rel.Parent != nil {
			return false, nil
		}
		i, err := s.Get(ctx, to, child)
		if err != nil {
			return false, err
		}
		if outside, err := s.q.HasCrossParent(ctx, i.ID); err != nil || outside {
			return false, err
		}
	}
	switch l.Rel {
	case "parent":
		err = s.SetParent(ctx, to, number, actor, other)
	case "child":
		err = s.SetParent(ctx, to, other, actor, number)
	case "blocked_by":
		err = s.AddBlocker(ctx, to, number, actor, other)
	case "blocks":
		err = s.AddBlocking(ctx, to, number, actor, other)
	}
	for _, rule := range []error{ErrSelfRelation, ErrParentCycle, ErrDepth, ErrBlockCycle, ErrRelation, ErrNotFound} {
		if errors.Is(err, rule) {
			return false, nil
		}
	}
	return err == nil, err
}
