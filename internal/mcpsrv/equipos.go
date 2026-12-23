package mcpsrv

// Los equipos de la organización, para saber a quién mencionar o pedir revisión. Lo decide /api/v1.

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type teamsInput struct {
	Org    string `json:"org" jsonschema:"la organización"`
	Member string `json:"member,omitempty" jsonschema:"solo los equipos de esa cuenta; @me para los tuyos"`
	Cursor string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
}

type teamInput struct {
	Org  string `json:"org" jsonschema:"la organización"`
	Team string `json:"team" jsonschema:"el nombre corto del equipo"`
}

type teamRow struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Parent      string   `json:"parent"`
	Members     int      `json:"members"`
	Subteams    []string `json:"subteams"`
	People      []struct {
		Handle     string `json:"handle"`
		Kind       string `json:"kind"`
		Maintainer bool   `json:"maintainer"`
	} `json:"people"`
	Projects []struct {
		Project string `json:"project"`
		Role    string `json:"role"`
		From    string `json:"from"`
	} `json:"projects"`
	ReviewAssignment struct {
		Method string `json:"method"`
		Count  int    `json:"count"`
	} `json:"review_assignment"`
}

func registerTeams(srv *mcp.Server, s *session) {
	add(srv, "list_teams", "Equipos de la organización", "Los equipos de una organización: nombre corto, miembros y de cuál cuelgan. Sirve para mencionar o pedir revisión a organización/equipo. Pide org.read.", true, s.listTeams)
	add(srv, "get_team", "Miembros de un equipo", "Quién está en un equipo, qué subequipos tiene y a qué proyectos llega. Pide org.read.", true, s.getTeam)
}

func teamsPath(org string) (string, error) {
	org = strings.TrimSpace(org)
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	return "/api/v1/orgs/" + url.PathEscape(org) + "/teams", nil
}

func (s *session) listTeams(ctx context.Context, in teamsInput) (string, error) {
	path, err := teamsPath(in.Org)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Member != "" {
		q.Set("member", in.Member)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var pg struct {
		Data       []teamRow `json:"data"`
		NextCursor string    `json:"next_cursor"`
	}
	if err := s.get(ctx, path, &pg); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(pg.Data) == 0 {
		if in.Member != "" {
			t.line("No está en ningún equipo.")
		} else {
			t.line("La organización no tiene equipos.")
		}
		return t.finish(), nil
	}
	// Nombres y descripciones los escribió quien administra la organización.
	t.open()
	for _, x := range pg.Data {
		under := ""
		if x.Parent != "" {
			under = " (dentro de " + t.inline(x.Parent, 80) + ")"
		}
		t.line("%s/%s%s: %d miembros. %s %s", in.Org, t.inline(x.Slug, 80), under, x.Members, t.inline(x.Name, 120), t.inline(x.Description, 200))
	}
	t.close()
	if pg.NextCursor != "" {
		t.line("Hay más: cursor=%s", pg.NextCursor)
	}
	return t.finish(), nil
}

func (s *session) getTeam(ctx context.Context, in teamInput) (string, error) {
	path, err := teamsPath(in.Org)
	if err != nil {
		return "", err
	}
	team := strings.TrimSpace(in.Team)
	if team == "" || team == "." || team == ".." || strings.ContainsAny(team, "/?#%") {
		return "", errors.New("«team» es el nombre corto del equipo")
	}
	var x teamRow
	if err := s.get(ctx, path+"/"+url.PathEscape(team), &x); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.open()
	t.line("%s/%s: %s. %s", in.Org, t.inline(x.Slug, 80), t.inline(x.Name, 120), t.inline(x.Description, 200))
	if rv := x.ReviewAssignment; rv.Method == "turno" || rv.Method == "carga" {
		t.line("Las revisiones que se le piden se reparten por %s, a %d.", rv.Method, rv.Count)
	}
	for _, m := range x.People {
		role := ""
		if m.Maintainer {
			role = ", mantiene el equipo"
		}
		t.line("  @%s (%s%s)", t.inline(m.Handle, 80), t.inline(m.Kind, 20), role)
	}
	for _, sub := range x.Subteams {
		t.line("  subequipo %s", t.inline(sub, 80))
	}
	for _, r := range x.Projects {
		from := ""
		if r.From != "" {
			from = ", heredado de " + t.inline(r.From, 80)
		}
		t.line("  llega a %s/%s (%s%s)", in.Org, t.inline(r.Project, 80), t.inline(enclaro.Rol(r.Role), 40), from)
	}
	t.close()
	return t.finish(), nil
}
