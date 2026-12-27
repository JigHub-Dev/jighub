package mcpsrv

// list_organizations y org_rule_violations: `jh organizaciones` y `jh organizacion incumplimientos`. Los nombres son texto
// ajeno.

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type orgViolationsInput struct {
	Org string `json:"org" jsonschema:"nombre de la organización"`
	cursorInput
	textInput
}

func registerOrgLists(srv *mcp.Server, s *session) {
	add(srv, "list_organizations", "Tus organizaciones", "Las organizaciones de las que eres miembro, con tu papel en cada una. Para saber dónde puedes crear un proyecto o qué «org» pedir en las demás herramientas. Pide org.read.", true, s.listOrganizations)
	add(srv, "org_rule_violations", "Lo que no cumple las reglas", "Qué incumple las reglas de una organización (org_rules) y cómo arreglarlo. Solo dueños.", true, s.orgRuleViolations)
}

func (s *session) listOrganizations(ctx context.Context, in listInput) (string, error) {
	var d page[struct {
		Slug string `json:"slug"`
		Name string `json:"name"`
		Role string `json:"role"`
	}]
	missing, err := s.getMine(ctx, withCursor("/api/v1/orgs", in.Cursor), &d)
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		if len(missing.sso)+len(missing.strong) == 0 {
			t.line("No eres miembro de ninguna organización.")
		}
		t.pending(missing)
		return t.finish(), nil
	}
	t.open()
	for _, o := range d.Data {
		t.line("- %s · %s · %s", t.inline(o.Slug, 80), t.inline(enclaro.Rol(o.Role), 40), t.inline(o.Name, 120))
	}
	t.close()
	t.pending(missing)
	d.more(t)
	return t.finish(), nil
}

func (s *session) orgRuleViolations(ctx context.Context, in orgViolationsInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	var d page[struct {
		Rule    string `json:"rule"`
		Kind    string `json:"kind"`
		Project string `json:"project"`
		Handle  string `json:"handle"`
		Name    string `json:"name"`
		Blocked bool   `json:"blocked"`
		Count   int    `json:"count"`
		Fix     string `json:"fix"`
	}]
	if err := s.get(ctx, withCursor(base+"/rules/violations", in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("Nada incumple las reglas.")
		return t.finish(), nil
	}
	t.open()
	for _, v := range d.Data {
		line := "- " + t.inline(v.Rule, 40) + " · " + t.inline(v.Kind, 40)
		for _, x := range []string{v.Project, v.Handle, v.Name} {
			if x != "" {
				line += " · " + t.inline(x, 120)
			}
		}
		if v.Count > 0 {
			line += " · " + strconv.Itoa(v.Count)
		}
		if v.Blocked {
			line += " · ya no sirve en la organización"
		}
		t.line("%s. Arreglo: %s", line, t.inline(v.Fix, 300))
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}
