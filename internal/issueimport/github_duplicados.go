package issueimport

// De qué issue es duplicado uno de GitHub. La API REST solo dice que lo es; el original está en la cronología, que se lee
// por GraphQL y pide token. Sin token queda la línea «Duplicate of #N» que GitHub reconoce en un comentario de quien
// triaja. Sin ninguna de las dos no se inventa: queda como «no se hará» y se dice.

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const duplicateQuery = `query($owner:String!,$name:String!,$number:Int!){repository(owner:$owner,name:$name){issue(number:$number){
timelineItems(last:20,itemTypes:[MARKED_AS_DUPLICATE_EVENT,UNMARKED_AS_DUPLICATE_EVENT]){nodes{__typename
... on MarkedAsDuplicateEvent{duplicate{... on Issue{number}} canonical{... on Issue{number repository{nameWithOwner}}}}
... on UnmarkedAsDuplicateEvent{duplicate{... on Issue{number}}}}}}}}`

// duplicateLineRE es la línea con la que GitHub marca un duplicado desde un comentario.
var duplicateLineRE = regexp.MustCompile(`(?im)^duplicate of #([0-9]{1,9})\.?[ \t\r]*$`)

// duplicateOf anota en out el original de i, o que no se sabe.
func (g *GitHub) duplicateOf(ctx context.Context, i Issue, source string, out *issueLinks) error {
	link := func(original int) {
		out.list = append(out.list, originLink{duplicate: true, source: source, from: i.Number, to: original})
	}
	if g.Authenticated() {
		original, outside, said, err := g.markedDuplicate(ctx, i.Number)
		var rl *RateLimitError
		switch {
		case errors.As(err, &rl), errors.Is(err, ErrBudget), ctx.Err() != nil:
			return err
		case err != nil || !said: // el token no llega a la cronología, o no dice nada: quedan los comentarios
		case outside:
			out.outside++
			return nil
		case original > 0 && original != i.Number:
			link(original)
			return nil
		default:
			out.unknown++
			return nil
		}
	}
	original, err := g.duplicateComment(ctx, i.Number)
	if err != nil {
		return err
	}
	if original > 0 && original != i.Number {
		link(original)
		return nil
	}
	out.unknown++
	out.retry = !g.Authenticated()
	return nil
}

// markedDuplicate lee de la cronología la última vez que el issue number se marcó o desmarcó como duplicado. said es que
// hubo alguna; original es 0 si se desmarcó o el original no es un issue; outside, que está en otro repositorio.
func (g *GitHub) markedDuplicate(ctx context.Context, number int) (original int, outside, said bool, err error) {
	type ref struct {
		Number     int `json:"number"`
		Repository *struct {
			Name string `json:"nameWithOwner"`
		} `json:"repository"`
	}
	var out struct {
		Repository *struct {
			Issue *struct {
				Timeline struct {
					Nodes Bounded[struct {
						Type      string `json:"__typename"`
						Duplicate *ref   `json:"duplicate"`
						Canonical *ref   `json:"canonical"`
					}] `json:"nodes"`
				} `json:"timelineItems"`
			} `json:"issue"`
		} `json:"repository"`
	}
	if err := g.GraphQL(ctx, duplicateQuery, map[string]any{"owner": g.repo.Owner, "name": g.repo.Name, "number": number}, &out); err != nil {
		return 0, false, false, err
	}
	if out.Repository == nil || out.Repository.Issue == nil {
		return 0, false, false, nil
	}
	for _, e := range out.Repository.Issue.Timeline.Nodes {
		if e.Duplicate == nil || e.Duplicate.Number != number {
			continue
		}
		original, outside, said = 0, false, true
		if c := e.Canonical; e.Type == "MarkedAsDuplicateEvent" && c != nil && c.Number > 0 && c.Repository != nil {
			if strings.EqualFold(c.Repository.Name, g.repo.Full()) {
				original = c.Number
			} else {
				outside = true
			}
		}
	}
	return original, outside, said, nil
}

// duplicateComment es el original que dice el último comentario «Duplicate of #N» de alguien del repositorio; 0 si no hay.
func (g *GitHub) duplicateComment(ctx context.Context, number int) (int, error) {
	original := 0
	first := g.path("/issues/"+strconv.Itoa(number)+"/comments", url.Values{"per_page": {"100"}})
	err := g.each(ctx, first, g.Max.ThreadPages, func(raw json.RawMessage) error {
		var c struct {
			Body string `json:"body"`
			Role string `json:"author_association"`
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			return g.unreadable(err)
		}
		if !slices.Contains([]string{"OWNER", "MEMBER", "COLLABORATOR"}, c.Role) { // otra persona no marca nada
			return nil
		}
		if found := duplicateLineRE.FindStringSubmatch(c.Body); found != nil {
			original, _ = strconv.Atoi(found[1])
		}
		return nil
	})
	if errors.Is(err, ErrLimit) && !errors.Is(err, ErrBudget) { // un hilo enorme: vale lo que se haya visto
		err = nil
	}
	return original, err
}
