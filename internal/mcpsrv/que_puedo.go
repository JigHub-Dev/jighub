package mcpsrv

// `what_can_i_do`: lo primero que pregunta un agente al llegar a un proyecto, sobre GET …/what-can-i-do. Los títulos de issues
// y los nombres de archivos son texto ajeno; lo demás lo dice jighub.

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type whatCanIn struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto"`
	Org     string `json:"org,omitempty" jsonschema:"en lugar de project: nombre corto de la organización, para lo que puedes en ella"`
}

func registerWhatCanIDo(srv *mcp.Server, s *session) {
	add(srv, "what_can_i_do", "Qué puedo hacer aquí", "Empieza aquí en un proyecto (u org): qué puedes con tu token y qué no, a quién pedirlo, cómo contribuir y lo que solo hace una persona.", true, s.whatCanIDo)
}

func (s *session) whatCanIDo(ctx context.Context, in whatCanIn) (string, error) {
	if in.Project == "" && in.Org != "" {
		return s.whatCanIDoInOrg(ctx, in.Org)
	}
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var x struct {
		Project  string `json:"project"`
		Archived bool   `json:"archived"`
		Role     string `json:"role"`
		You      *struct {
			Handle      string `json:"handle"`
			Kind        string `json:"kind"`
			Responsible string `json:"responsible"`
		} `json:"you"`
		Can []struct {
			Permission string `json:"permission"`
			Label      string `json:"label"`
		} `json:"can"`
		Cannot []struct {
			Permission string `json:"permission"`
			Label      string `json:"label"`
			How        string `json:"how"`
		} `json:"cannot"`
		Contribute struct {
			ProposalsWho          string `json:"proposals_who"`
			RequiresAcceptedIssue bool   `json:"requires_accepted_issue"`
			Jig                   string `json:"jig"`
			Issues                bool   `json:"issues"`
			Discussions           bool   `json:"discussions"`
			Guides                []struct {
				Key  string `json:"key"`
				Path string `json:"path"`
				From string `json:"from"`
			} `json:"guides"`
		} `json:"contribute"`
		Starters []struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
		} `json:"starters"`
		PeopleOnly []string `json:"people_only"`
		OrgOwners  []string `json:"org_owners"`
	}
	if err := s.get(ctx, base+"/what-can-i-do", &x); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	role := "sin rol en el proyecto"
	if x.Role != "" {
		role = "rol " + rolDicho(x.Role)
	}
	head := t.inline(x.Project, 200) + ": " + role
	if y := x.You; y != nil {
		head += ". Eres @" + t.inline(y.Handle, 80)
		if y.Responsible != "" {
			head += ", a cargo de @" + t.inline(y.Responsible, 80)
		}
	}
	t.line("%s.", head)
	if x.Archived {
		t.line("El proyecto está archivado: es de solo lectura.")
	}

	can := map[string]bool{}
	labels := make([]string, 0, len(x.Can))
	for _, a := range x.Can {
		can[a.Permission] = true
		labels = append(labels, a.Label+" ("+a.Permission+")")
	}
	if len(labels) > 0 {
		t.line("\nPuedes: %s.", strings.Join(labels, "; "))
	}
	if len(x.Cannot) > 0 {
		t.line("\nNo puedes:")
		for _, a := range x.Cannot {
			t.line("- %s (%s): %s", a.Label, a.Permission, oneLine(a.How, 300))
		}
	}

	c := x.Contribute
	t.line("\nCómo se contribuye:")
	switch {
	case can["project.land"] && c.Jig != "none":
		t.line("- Puedes entrar cambios. Antes, can_land; las órdenes de jig para este proyecto salen en get_project.")
	case can["project.land"]:
		t.line("- Puedes entrar cambios con write_files (esta instalación no ofrece jig desde fuera). Antes, can_land.")
	case can["project.propose"]:
		t.line("- %s", howToPropose)
	default:
		t.line("- Ahora no puedes entrar ni proponer cambios aquí.")
	}
	if c.RequiresAcceptedIssue {
		t.line("- Una propuesta necesita un issue aceptado.")
	}
	if can["project.comment"] && c.Issues {
		t.line("- Puedes abrir y comentar issues (search_issues antes, para no duplicar).")
	}
	if can["project.comment"] && c.Discussions {
		t.line("- Las dudas e ideas van en discusiones (list_discussions).")
	}
	if len(c.Guides) > 0 {
		names := make([]string, len(c.Guides))
		for i, g := range c.Guides {
			names[i] = t.inline(g.Path, 200)
			if g.From != "" {
				names[i] += " (de " + t.inline(g.From, 120) + ")"
			}
		}
		t.line("- Lee antes sus reglas con contributing: %s.", strings.Join(names, ", "))
	}

	if len(x.Starters) > 0 {
		t.line("\nPara empezar (get_issue):")
		t.open()
		for _, i := range x.Starters {
			t.line("#%d %s", i.Number, t.inline(i.Title, 200))
		}
		t.close()
	}
	if len(x.PeopleOnly) > 0 {
		t.line("\nSolo puede una persona: %s. Si hace falta, ask_question.", strings.Join(x.PeopleOnly, "; "))
	}
	if len(x.Cannot) > 0 {
		t.owners(x.OrgOwners)
	}
	return t.finish(), nil
}

func (t *text) owners(handles []string) {
	if len(handles) == 0 {
		return
	}
	names := make([]string, len(handles))
	for i, h := range handles {
		names[i] = "@" + t.inline(h, 80)
	}
	t.line("\nDueños de la organización: %s.", strings.Join(names, ", "))
}

func (s *session) whatCanIDoInOrg(ctx context.Context, org string) (string, error) {
	base, err := orgPath(org)
	if err != nil {
		return "", err
	}
	var x struct {
		Org  string `json:"org"`
		Role string `json:"role"`
		Can  []struct {
			Permission string `json:"permission"`
			Label      string `json:"label"`
		} `json:"can"`
		Cannot []struct {
			Permission string `json:"permission"`
			Label      string `json:"label"`
			How        string `json:"how"`
		} `json:"cannot"`
		Owners []string `json:"org_owners"`
	}
	if err := s.get(ctx, base+"/what-can-i-do", &x); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("%s: rol %s.", t.inline(x.Org, 80), rolDicho(x.Role))
	labels := make([]string, len(x.Can))
	for i, a := range x.Can {
		labels[i] = a.Label + " (" + a.Permission + ")"
	}
	if len(labels) > 0 {
		t.line("\nPuedes: %s.", strings.Join(labels, "; "))
	}
	if len(x.Cannot) > 0 {
		t.line("\nNo puedes:")
		for _, a := range x.Cannot {
			t.line("- %s (%s): %s", a.Label, a.Permission, oneLine(a.How, 300))
		}
	}
	t.owners(x.Owners)
	return t.finish(), nil
}
