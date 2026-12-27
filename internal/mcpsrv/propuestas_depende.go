package mcpsrv

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type proposalDependenciesInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Proposal int    `json:"proposal" jsonschema:"número de la propuesta"`
	Add      []int  `json:"add,omitempty" jsonschema:"números de propuestas que tienen que entrar antes que esta"`
	Remove   []int  `json:"remove,omitempty" jsonschema:"números de propuestas de las que deja de depender"`
}

// maxDependencyChanges acota lo que una sola llamada manda.
const maxDependencyChanges = 20

func registerProposalDependencies(srv *mcp.Server, s *session) {
	add(srv, "set_proposal_dependencies", "Dependencias de una propuesta", "Hace que una propuesta no entre antes que otras (add), sin estar hecha sobre ellas, o lo quita (remove; un agente solo quita las que puso él, y la que puso quien puede unir solo la quita quien puede unir). Sin add ni remove dice de cuáles depende y cuáles la esperan.", false, s.setProposalDependencies)
}

func (s *session) setProposalDependencies(ctx context.Context, in proposalDependenciesInput) (string, error) {
	path, err := proposalPath(in.Project, in.Proposal)
	if err != nil {
		return "", err
	}
	path += "/dependencies"
	if len(in.Add)+len(in.Remove) > maxDependencyChanges {
		return "", fmt.Errorf("como mucho %d cambios de una vez", maxDependencyChanges)
	}
	var done []string
	for _, n := range in.Add {
		if err := s.call(ctx, http.MethodPut, path+"/"+strconv.Itoa(n), nil, nil); err != nil {
			return "", aMedias(fmt.Errorf("al depender de #%d: %w", n, err), done)
		}
		done = append(done, "ahora depende de #"+strconv.Itoa(n))
	}
	for _, n := range in.Remove {
		if err := s.call(ctx, http.MethodDelete, path+"/"+strconv.Itoa(n), nil, nil); err != nil {
			return "", aMedias(fmt.Errorf("al quitar #%d: %w", n, err), done)
		}
		done = append(done, "ya no depende de #"+strconv.Itoa(n))
	}
	type other struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		State  string `json:"state"`
	}
	var out struct {
		DependsOn []other `json:"depends_on"`
		Blocks    []other `json:"blocks"`
		Blocked   bool    `json:"blocked"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return sinReleer(done, err)
	}
	t := newText(ctx, textInput{})
	states := map[string]string{"open": "abierta", "draft": "borrador", "merged": "ya entró", "closed": "cerrada sin unir", "reverted": "entró y se revirtió"}
	if len(out.DependsOn) == 0 {
		t.line("%s", s.dice("No depende de ninguna."))
	}
	for _, d := range out.DependsOn {
		t.line(s.dice("Depende de #%d (%s): %s"), d.Number, states[d.State], t.inline(d.Title, 120))
	}
	for _, d := range out.Blocks {
		t.line(s.dice("La espera #%d (%s): %s"), d.Number, states[d.State], t.inline(d.Title, 120))
	}
	if out.Blocked {
		t.line("%s", s.dice("No se puede unir todavía."))
	}
	return t.finish(), nil
}
