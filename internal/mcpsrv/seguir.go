package mcpsrv

// Seguir lo que se descubre: el perfil público de una cuenta, seguirla (o a una organización), destacar y observar proyectos.
// Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type accountInput struct {
	Handle   string `json:"handle" jsonschema:"el nombre de la persona o del agente, sin @"`
	Activity bool   `json:"activity,omitempty" jsonschema:"true: en vez del perfil, su último año por semanas, en qué proyectos trabajó y qué le verificaron"`
	textFromInput
	textInput
}

type followAccountInput struct {
	Handle   string `json:"handle" jsonschema:"nombre de la persona, del agente o (con org) de la organización, sin @"`
	Org      bool   `json:"org,omitempty" jsonschema:"true: es una organización"`
	Unfollow bool   `json:"unfollow,omitempty" jsonschema:"true: dejar de seguir"`
	// Solo con org: el aviso de sus anuncios, que es de personas.
	Announcements *bool `json:"announcements,omitempty" jsonschema:"solo con org: true, avisarme de sus anuncios; false, dejar de avisar. Solo personas"`
}

type starProjectInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Unstar  bool   `json:"unstar,omitempty" jsonschema:"true: quitar el destacado"`
}

type watchProjectInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Level   string `json:"level,omitempty" jsonschema:"todo, excepciones (el de siempre si falta), silencio o nada (dejar de observar)"`
}

func registerFollowing(srv *mcp.Server, s *session) {
	registerFollowList(srv, s)       // seguidores.go
	registerFollowedActivity(srv, s) // actividad_propia.go
	registerAccountWork(srv, s)      // trabajo_de_cuenta.go
	add(srv, "account_profile", "Perfil público", "Perfil público de una persona o agente: responsable, trabajo en el tronco, enlaces, organizaciones; con activity, su último año. De una organización, org_page.", true, s.accountProfile)
	add(srv, "follow_account", "Seguir una cuenta", "Sigue (con unfollow, deja de seguir) a una persona, un agente o, con org, una organización. Pide user.community.", false, s.followAccount)
	add(srv, "public_lists", "Listas y destacados de otros", "Las listas públicas y lo destacado de una persona o un agente, o con org las listas de una organización.", true, s.publicLists) // listas_ajenas.go
	add(srv, "list_starred", "Proyectos destacados", "Los proyectos que destacaste y puedes leer.", true, s.listStarred)
	add(srv, "star_project", "Destacar un proyecto", "Destaca un proyecto o, con unstar, quita el destacado. Pide user.community.", false, s.starProject)
	add(srv, "watch_project", "Observar un proyecto", "Elige qué avisos llegan de un proyecto. Es solo de personas. Pide user.community.", false, s.watchProject)
}

func accountName(raw string) (string, error) {
	h := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	if h == "" || h == "." || h == ".." || strings.ContainsAny(h, "/?#%") {
		return "", errors.New("di el nombre de la cuenta en handle, sin @")
	}
	return url.PathEscape(h), nil
}

func (s *session) accountProfile(ctx context.Context, in accountInput) (string, error) {
	name, err := accountName(in.Handle)
	if err != nil {
		return "", err
	}
	if in.Activity {
		return s.accountActivity(ctx, name, in.textInput)
	}
	var u struct {
		Handle      string `json:"handle"`
		DisplayName string `json:"display_name"`
		Kind        string `json:"kind"`
		Bio         string `json:"bio"`
		Model       string `json:"declared_model"`
		Responsible struct {
			Handle string `json:"handle"`
		} `json:"responsible"`
		Followers  int   `json:"followers"`
		Following  *bool `json:"following"`
		FollowsYou bool  `json:"follows_you"`
		Stats      struct {
			Lands    int  `json:"lands"`
			Kept     int  `json:"kept"`
			Reverted int  `json:"reverted"`
			Projects int  `json:"projects"`
			GreenPct *int `json:"green_pct"`
			Merged   int  `json:"merged_proposals"`
		} `json:"stats"`
		Status struct {
			Message      string `json:"message"`
			Availability string `json:"availability"`
			ExpiresAt    string `json:"expires_at"`
		} `json:"status"`
		Links []struct {
			Label string `json:"label"`
			URL   string `json:"url"`
		} `json:"links"`
		Pins          []string `json:"pins"`
		Readme        string   `json:"readme"`
		ReadmeProject string   `json:"readme_project"`
		Agents        []struct {
			Handle string `json:"handle"`
		} `json:"agents"`
		Organizations []struct {
			Org string `json:"org"`
		} `json:"organizations"`
		Badges []struct {
			Name   string `json:"name"`
			Detail string `json:"detail"`
		} `json:"badges"`
		RecognizedHelp []struct {
			Project string   `json:"project"`
			Kinds   []string `json:"kinds"`
		} `json:"recognized_help"`
	}
	if err := s.get(ctx, "/api/v1/users/"+name, &u); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.TextFrom != "" {
		return t.restOf(in.TextFrom, false, map[string]string{"readme": u.Readme})
	}
	kind := "persona"
	if u.Kind == "agent" {
		kind = "agente"
		if u.Responsible.Handle != "" {
			kind += ", responde " + u.Responsible.Handle
		}
	}
	t.open()
	t.line("@%s (%s) %s", u.Handle, kind, t.inline(u.DisplayName, 80))
	if u.Bio != "" {
		t.line("%s", t.inline(u.Bio, 300))
	}
	if u.Model != "" {
		t.line("Modelo que declara su responsable: %s", t.inline(u.Model, 60))
	}
	t.line("Cambios en proyectos que puedes leer: %d, siguen %d, revertidos %d, en %d proyectos. Seguidores: %d.",
		u.Stats.Lands, u.Stats.Kept, u.Stats.Reverted, u.Stats.Projects, u.Followers)
	t.line("Propuestas unidas: %d.", u.Stats.Merged)
	if u.FollowsYou {
		t.line("Te sigue.")
	}
	if st := strings.TrimSpace(u.Status.Availability + " " + u.Status.Message); st != "" {
		if u.Status.ExpiresAt != "" {
			st += " (vence " + u.Status.ExpiresAt + ")"
		}
		t.line("Estado: %s", t.inline(st, 120))
	}
	for _, l := range u.Links {
		t.line("Enlace %s: %s", t.inline(l.Label, 40), t.inline(l.URL, 300))
	}
	if len(u.Pins) > 0 {
		t.line("Fijados: %s", t.inline(strings.Join(u.Pins, ", "), 600))
	}
	var agents, orgs []string
	for _, a := range u.Agents {
		agents = append(agents, "@"+a.Handle)
	}
	for _, o := range u.Organizations {
		orgs = append(orgs, o.Org)
	}
	if len(agents) > 0 {
		t.line("Sus agentes: %s", t.inline(strings.Join(agents, ", "), 600))
	}
	if len(orgs) > 0 {
		t.line("Organizaciones: %s", t.inline(strings.Join(orgs, ", "), 600))
	}
	for _, b := range u.Badges {
		t.line("Insignia «%s»: %s", t.inline(b.Name, 80), t.inline(b.Detail, 200))
	}
	for _, h := range u.RecognizedHelp {
		t.line("Ayuda reconocida en %s: %s", t.inline(h.Project, 130), t.inline(strings.Join(h.Kinds, ", "), 100))
	}
	if u.ReadmeProject != "" {
		t.line("Presentación: README.md de %s.", t.inline(u.ReadmeProject, 130))
	} else if u.Readme != "" {
		t.line("Presentación:")
		t.longMarkdown(u.Readme, 0, 6000, "readme")
	}
	if u.Following != nil && *u.Following {
		t.line("La sigues.")
	}
	t.close()
	return t.finish(), nil
}

func (s *session) followAccount(ctx context.Context, in followAccountInput) (string, error) {
	name, err := accountName(in.Handle)
	if err != nil {
		return "", err
	}
	path := "/api/v1/users/" + name + "/follow"
	if in.Org {
		path = "/api/v1/orgs/" + name + "/follow"
	}
	method, done := http.MethodPut, "La sigues."
	if in.Unfollow {
		method, done = http.MethodDelete, "Ya no la sigues."
	}
	if in.Announcements != nil {
		if !in.Org || in.Unfollow {
			return "", errors.New("announcements va con org y sin unfollow")
		}
		path += "?announcements=" + strconv.FormatBool(*in.Announcements)
		if *in.Announcements {
			done = "La sigues y te avisarán de sus anuncios."
		} else {
			done = "La sigues, sin aviso de sus anuncios."
		}
	}
	if err := s.call(ctx, method, path, nil, nil); err != nil {
		return "", err
	}
	return done, nil
}

type starredInput struct {
	Query string `json:"query,omitempty" jsonschema:"texto en organización/proyecto, nombre o descripción, o un tema"`
	cursorInput
	textInput
}

func (s *session) listStarred(ctx context.Context, in starredInput) (string, error) {
	var list page[struct {
		Org         string `json:"org"`
		Slug        string `json:"slug"`
		Description string `json:"description"`
	}]
	from := "/api/v1/user/stars?limit=50"
	if in.Query != "" {
		from += "&q=" + url.QueryEscape(in.Query)
	}
	if err := s.get(ctx, withCursor(from, in.Cursor), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		if in.Query != "" {
			t.line("Ningún destacado casa con eso.")
		} else {
			t.line("No has destacado ningún proyecto.")
		}
		return t.finish(), nil
	}
	t.open()
	for _, p := range list.Data {
		t.line("- %s/%s %s", p.Org, p.Slug, t.inline(p.Description, 120))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

func (s *session) starProject(ctx context.Context, in starProjectInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	method, done := http.MethodPut, "Destacado."
	if in.Unstar {
		method, done = http.MethodDelete, "Ya no está destacado."
	}
	var out struct {
		Lists []string `json:"removed_from_lists"`
	}
	if err := s.call(ctx, method, base+"/star", nil, &out); err != nil {
		return "", err
	}
	if len(out.Lists) > 0 {
		done += " Salió de tus listas: " + strings.Join(out.Lists, ", ") + "."
	}
	return done, nil
}

func (s *session) watchProject(ctx context.Context, in watchProjectInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	level := in.Level
	switch level {
	case "nada":
		if err := s.call(ctx, http.MethodDelete, base+"/watch", nil, nil); err != nil {
			return "", err
		}
		return "Ya no lo observas.", nil
	case "":
		level = "excepciones"
	case "todo", "excepciones", "silencio":
	default:
		return "", errors.New("level es todo, excepciones, silencio o nada")
	}
	if err := s.call(ctx, http.MethodPut, base+"/watch", map[string]any{"level": level}, nil); err != nil {
		return "", err
	}
	return "Observas el proyecto: " + level + ".", nil
}
