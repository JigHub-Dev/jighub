package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// set_project_relation: relaciona un issue con uno de otro proyecto de la organización, o quita la relación. Es la API
// (.../issues/{n}/project-relations), con sus permisos: aquí no hay ninguna regla propia.

type projectRelationInput struct {
	Project      string `json:"project" jsonschema:"org/proyecto"`
	Number       int    `json:"number"`
	Relation     string `json:"relation" jsonschema:"blocked_by, blocks, parent o sub_issue (el otro respecto a este)"`
	OtherProject string `json:"other_project" jsonschema:"proyecto del otro issue, de la misma organización (con o sin ella delante)"`
	OtherNumber  int    `json:"other_number"`
	Remove       bool   `json:"remove,omitempty" jsonschema:"true: quitar la relación"`
}

// projectRelation es una relación con otro proyecto tal como la da la API.
type projectRelation struct {
	Relation string `json:"relation"`
	Project  string `json:"project"`
	ref
}

func registerProjectRelations(srv *mcp.Server, s *session) {
	add(srv, "set_project_relation", "Relacionar issues de dos proyectos", "Dependencia o sub-issue entre issues de dos proyectos de la organización (en el mismo, update_issue); remove la quita. parent sustituye al que hubiera. Pide project.land en los dos.", false, s.setProjectRelation)
}

// relationWords dice una relación desde el issue que se lee.
func relationWords(rel string) string {
	switch rel {
	case "blocks":
		return "Bloquea a"
	case "parent":
		return "Sub-issue de"
	case "sub_issue":
		return "Sub-issue suyo:"
	}
	return "Lo bloquea"
}

func (t *text) projectRelations(rs []projectRelation) {
	for _, r := range rs {
		t.line("%s %s#%d (%s):", t.dice(relationWords(r.Relation)), t.inline(r.Project, 80), r.Number, t.claro(r.State))
		t.open() // el título lo escribió alguien
		t.line("  %s", t.inline(r.Title, 80))
		t.close()
	}
}

// previousParent es un padre de otro proyecto que fue sustituido.
type previousParent struct {
	Project    string `json:"project"`
	ReplacedBy string `json:"replaced_by"`
	ReplacedAt string `json:"replaced_at"`
	Removed    bool   `json:"removed"` // quitado a mano; si no, lo sustituyó otro padre
	ref
}

type previousBlocker struct {
	Project   string `json:"project"`
	RemovedBy string `json:"removed_by"`
	RemovedAt string `json:"removed_at"`
	ref
}

func (t *text) previousBlockers(ps []previousBlocker) {
	for _, p := range ps {
		t.line("Antes lo bloqueaba %s#%d; %s quitó el bloqueo (%s).", t.inline(p.Project, 80), p.Number, t.inline(p.RemovedBy, 80), t.inline(p.RemovedAt, 40))
	}
}

func (t *text) previousParents(ps []previousParent) {
	for _, p := range ps {
		how := t.dice("lo sustituyó")
		if p.Removed {
			how = t.dice("lo quitó")
		}
		t.line("Antes fue sub-issue de %s#%d; %s %s (%s).", t.inline(p.Project, 80), p.Number, how, t.inline(p.ReplacedBy, 80), t.inline(p.ReplacedAt, 40))
	}
}

func (s *session) setProjectRelation(ctx context.Context, in projectRelationInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	// other_project se da sin organización; con la de este proyecto delante, como se escribe «project», vale igual.
	other := strings.TrimSpace(in.OtherProject)
	if org, _, ok := strings.Cut(in.Project, "/"); ok {
		if o, rest, ok := strings.Cut(other, "/"); ok && strings.EqualFold(o, strings.TrimSpace(org)) {
			other = rest
		}
	}
	if in.Number <= 0 || in.OtherNumber <= 0 || other == "" {
		return "", errors.New("di number, other_project y other_number")
	}
	path := base + "/issues/" + strconv.Itoa(in.Number) + "/project-relations"
	var out struct {
		Relations []projectRelation `json:"project_relations"`
	}
	if in.Remove {
		if !slices.Contains([]string{"blocked_by", "blocks", "parent", "sub_issue"}, in.Relation) {
			return "", errors.New("relation es blocked_by, blocks, parent o sub_issue")
		}
		err = s.call(ctx, http.MethodDelete, path+"/"+in.Relation+"/"+url.PathEscape(other)+"/"+strconv.Itoa(in.OtherNumber), nil, &out)
	} else {
		err = s.post(ctx, path, map[string]any{"relation": in.Relation, "project": other, "number": in.OtherNumber}, &out)
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Guardado. %s#%d tiene %d relaciones con otros proyectos."), in.Project, in.Number, len(out.Relations))
	t.projectRelations(out.Relations)
	return t.finish(), nil
}
