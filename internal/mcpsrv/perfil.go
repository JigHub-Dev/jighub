package mcpsrv

// El perfil público de la cuenta del token y sus listas. Todo lo decide /api/v1.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type profileLinkInput struct {
	Label string `json:"label" jsonschema:"etiqueta"`
	URL   string `json:"url" jsonschema:"dirección https"`
}

type profileStatusInput struct {
	Message      string `json:"message,omitempty" jsonschema:"mensaje de estado"`
	Availability string `json:"availability,omitempty" jsonschema:"disponible, ocupada o fuera"`
	Expires      string `json:"expires,omitempty" jsonschema:"nunca, hora, hoy, semana o una fecha AAAA-MM-DD (hasta un año)"`
}

type profileInput struct {
	DisplayName *string             `json:"display_name,omitempty" jsonschema:"nombre visible"`
	Bio         *string             `json:"bio,omitempty" jsonschema:"biografía"`
	Company     *string             `json:"company,omitempty" jsonschema:"organización que se enseña"`
	Location    *string             `json:"location,omitempty" jsonschema:"lugar"`
	Links       *[]profileLinkInput `json:"links,omitempty" jsonschema:"reemplaza los enlaces"`
	Status      *profileStatusInput `json:"status,omitempty" jsonschema:"reemplaza el estado; vacío lo quita"`
	Pins        *[]string           `json:"pins,omitempty" jsonschema:"org/proyecto fijados; reemplaza"`
	Readme      *string             `json:"readme,omitempty" jsonschema:"presentación en markdown"`
	Hidden      *bool               `json:"hidden,omitempty" jsonschema:"ocultar el perfil; solo una persona"`
}

type profileListInput struct {
	Action         string   `json:"action" jsonschema:"create, edit o delete"`
	Slug           string   `json:"slug,omitempty" jsonschema:"dirección de la lista, para edit y delete"`
	Name           *string  `json:"name,omitempty" jsonschema:"nombre"`
	Description    *string  `json:"description,omitempty" jsonschema:"descripción"`
	Private        *bool    `json:"private,omitempty" jsonschema:"solo tú la ves"`
	AddProjects    []string `json:"add_projects,omitempty" jsonschema:"org/proyecto que ya destacaste"`
	RemoveProjects []string `json:"remove_projects,omitempty" jsonschema:"org/proyecto que se quitan"`
	MoveUp         string   `json:"move_up,omitempty" jsonschema:"org/proyecto que sube un puesto, con edit"`
	MoveDown       string   `json:"move_down,omitempty" jsonschema:"org/proyecto que baja un puesto, con edit"`
	idemInput
}

type noProfileInput struct{}

func registerOwnProfile(srv *mcp.Server, s *session) {
	add(srv, "my_profile", "Tu perfil", "Los campos públicos del perfil de tu cuenta y tus listas de proyectos.", true, s.myProfile)
	add(srv, "edit_profile", "Cambiar tu perfil", "Cambia campos públicos del perfil de tu cuenta; lo que no mandas se queda. No toca correo, contraseña ni entradas. Necesita el permiso user.profile.", false, s.editProfile)
	addCreate(srv, "manage_profile_list", "Listas de tu perfil", "Crea, cambia o borra una lista de proyectos de tu perfil. Necesita el permiso user.profile. Borra solo si te lo pidieron.", s.manageProfileList)
}

func (s *session) myProfile(ctx context.Context, _ noProfileInput) (string, error) {
	var profile, lists json.RawMessage
	if err := s.get(ctx, "/api/v1/user/profile", &profile); err != nil {
		return "", err
	}
	if err := s.get(ctx, "/api/v1/user/lists", &lists); err != nil {
		return "", err
	}
	out, err := json.Marshal(map[string]json.RawMessage{"profile": profile, "lists": lists})
	return string(out), err
}

func (s *session) editProfile(ctx context.Context, in profileInput) (string, error) {
	if err := s.call(ctx, http.MethodPatch, "/api/v1/user/profile", in, nil); err != nil {
		return "", err
	}
	return s.dice("Perfil guardado."), nil
}

func (s *session) manageProfileList(ctx context.Context, in profileListInput) (string, error) {
	slug := strings.TrimSpace(in.Slug)
	if in.Action != "create" && (slug == "" || slug == "." || slug == ".." || strings.ContainsAny(slug, "/?#%")) {
		return "", errors.New("«slug» es la dirección de la lista")
	}
	body := map[string]any{}
	if in.Name != nil {
		body["name"] = *in.Name
	}
	if in.Description != nil {
		body["description"] = *in.Description
	}
	if in.Private != nil {
		body["private"] = *in.Private
	}
	if len(in.AddProjects) > 0 {
		body["add_projects"] = in.AddProjects
	}
	if len(in.RemoveProjects) > 0 {
		body["remove_projects"] = in.RemoveProjects
	}
	if in.MoveUp != "" {
		body["move_up"] = in.MoveUp
	}
	if in.MoveDown != "" {
		body["move_down"] = in.MoveDown
	}
	var got struct {
		URL string `json:"url"`
	}
	path := "/api/v1/user/lists/" + url.PathEscape(slug)
	switch in.Action {
	case "create":
		if err := s.post(ctx, "/api/v1/user/lists", body, &got); err != nil {
			return "", err
		}
		return "Lista creada: " + got.URL + s.deshacer("manage_profile_list con action=delete y el slug de la lista (el final de su enlace)"), nil
	case "edit":
		if err := s.call(ctx, http.MethodPatch, path, body, &got); err != nil {
			return "", err
		}
		return "Lista guardada: " + got.URL, nil
	case "delete":
		if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return "", err
		}
		return "Lista borrada.", nil
	}
	return "", errors.New("«action» es create, edit o delete")
}
