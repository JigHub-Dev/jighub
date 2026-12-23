package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type manageTeamInput struct {
	Org         string `json:"org" jsonschema:"la organización"`
	Team        string `json:"team" jsonschema:"el nombre corto del equipo"`
	Action      string `json:"action" jsonschema:"create, edit, add_member (lo pide), remove_member, join_requests, reject_request o review_assignment"`
	Method      string `json:"method,omitempty" jsonschema:"para review_assignment: off, turno o carga"`
	Count       int    `json:"count,omitempty" jsonschema:"para review_assignment: a cuántas personas, de 1 a 10"`
	Handle      string `json:"handle,omitempty" jsonschema:"para add_member, remove_member y reject_request: el nombre de usuario"`
	Name        string `json:"name,omitempty" jsonschema:"para create y edit"`
	Description string `json:"description,omitempty" jsonschema:"para create y edit"`
	idemInput
}

func registerTeamManage(srv *mcp.Server, s *session) {
	addCreate(srv, "manage_team", "Crear un equipo o cambiar quién está", "Crea o edita equipos, miembros, peticiones de entrar y el reparto de revisiones del equipo. Pide org.teams. Por aquí nadie suma ni acepta: add_member lo pide y lo acepta una persona; un agente solo quita lo que pidió él.", s.manageTeam)
}

func (s *session) manageTeam(ctx context.Context, in manageTeamInput) (string, error) {
	path, err := teamsPath(in.Org)
	if err != nil {
		return "", err
	}
	bad := func(v string) bool { return v == "" || v == "." || v == ".." || strings.ContainsAny(v, "/?#%") }
	if bad(in.Team) {
		return "", errors.New("«team» es el nombre corto del equipo")
	}
	t := &text{}
	switch in.Action {
	case "create":
		body := map[string]any{"slug": in.Team, "name": in.Name, "description": in.Description}
		var made struct {
			URL string `json:"url"`
		}
		if err := s.call(ctx, http.MethodPost, path, body, &made); err != nil {
			return "", err
		}
		t.line("Equipo creado.")
		if made.URL != "" {
			t.line("%s", t.inline(made.URL, 300))
		}
		t.line("Suma a su gente con action=add_member.")
	case "edit":
		body := map[string]any{}
		if in.Name != "" {
			body["name"] = in.Name
		}
		if in.Description != "" {
			body["description"] = in.Description
		}
		if len(body) == 0 {
			return "", errors.New("pon «name» o «description»")
		}
		if err := s.call(ctx, http.MethodPatch, path+"/"+url.PathEscape(in.Team), body, nil); err != nil {
			return "", err
		}
		t.line("Equipo cambiado.")
	case "review_assignment":
		if in.Method != "off" && in.Method != "turno" && in.Method != "carga" {
			return "", errors.New("«method» es off, turno o carga")
		}
		body := map[string]any{"review_assignment": map[string]any{"method": in.Method, "count": in.Count}}
		if err := s.call(ctx, http.MethodPatch, path+"/"+url.PathEscape(in.Team), body, nil); err != nil {
			return "", err
		}
		t.line("Reparto de revisiones guardado.")
	case "add_member", "remove_member":
		handle := strings.TrimPrefix(in.Handle, "@")
		if bad(handle) {
			return "", errors.New("«handle» es el nombre de usuario")
		}
		member := path + "/" + url.PathEscape(in.Team) + "/members/" + url.PathEscape(handle)
		if in.Action == "remove_member" {
			if err := s.call(ctx, http.MethodDelete, member, nil, nil); err != nil {
				return "", err
			}
			t.line("Fuera del equipo, o retirada la petición.")
			break
		}
		// Por MCP sumar es siempre pedirlo (ask): un equipo da accesos y los da una persona.
		var asked struct {
			Message string `json:"message"`
		}
		if err := s.call(ctx, http.MethodPut, member+"?ask=true", nil, &asked); err != nil {
			return "", err
		}
		t.line("%s", asked.Message)
	case "join_requests":
		var rs []struct {
			Account     string `json:"account"`
			RequestedBy string `json:"requested_by"`
		}
		if err := s.get(ctx, path+"/"+url.PathEscape(in.Team)+"/join-requests", &rs); err != nil {
			return "", err
		}
		if len(rs) == 0 {
			t.line("No hay peticiones pendientes.")
		}
		for _, r := range rs {
			if r.RequestedBy != "" {
				t.line("@%s pide que entre @%s.", r.RequestedBy, r.Account)
				continue
			}
			t.line("@%s pide entrar.", r.Account)
		}
	case "reject_request":
		handle := strings.TrimPrefix(in.Handle, "@")
		if bad(handle) {
			return "", errors.New("«handle» es el nombre de usuario")
		}
		if err := s.call(ctx, http.MethodPost, path+"/"+url.PathEscape(in.Team)+"/join-requests/"+url.PathEscape(handle), map[string]any{"accept": false}, nil); err != nil {
			return "", err
		}
		t.line("Rechazada.")
	case "accept_request":
		return "", errors.New("aceptar da acceso y lo hace una persona: en la ficha del equipo, en la web, o con su jh")
	default:
		return "", errors.New("«action» es create, edit, add_member, remove_member, join_requests, reject_request o review_assignment")
	}
	return t.finish(), nil
}
