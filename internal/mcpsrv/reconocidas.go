package mcpsrv

// La ayuda que no deja commits (responder, revisar, documentar, probar, traducir, diseñar), que quien mantiene anota a mano.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type recognizeHelpInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Handle  string `json:"handle" jsonschema:"la cuenta, persona o agente"`
	Kind    string `json:"kind,omitempty" jsonschema:"responder, revisar, documentar, probar, traducir o disenar; al quitar, vacío quita todas"`
	Remove  bool   `json:"remove,omitempty" jsonschema:"true: quita lo anotado; si la cuenta es la tuya, te quitas y no te vuelven a anotar en el proyecto"`
	Restore bool   `json:"restore,omitempty" jsonschema:"true: deshaces haberte quitado; solo una persona"`
}

func registerRecognizedHelp(srv *mcp.Server, s *session) {
	add(srv, "recognize_help", "Reconocer una ayuda sin commits", "Quien mantiene anota que una cuenta ayudó sin escribir código; sale en project_contributors, en su perfil y en los créditos, sin cifras. Con remove se quita; con restore vuelve lo que uno mismo quitó. Solo si te lo pidieron.", false, s.recognizeHelp)
}

func (s *session) recognizeHelp(ctx context.Context, in recognizeHelpInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	name, err := accountName(in.Handle)
	if err != nil {
		return "", err
	}
	switch {
	case in.Remove && in.Restore:
		return "", errors.New("remove y restore no van juntos")
	case in.Restore:
		if err := s.call(ctx, http.MethodPost, base+"/help-credits/"+name+"/restore", nil, nil); err != nil {
			return "", err
		}
		return s.dice("Vuelve a salir lo que tenía anotado."), nil
	case in.Remove:
		path := base + "/help-credits/" + name
		if in.Kind != "" {
			path += "?" + url.Values{"kind": {in.Kind}}.Encode()
		}
		var out struct {
			Declined bool `json:"declined"`
		}
		if err := s.call(ctx, http.MethodDelete, path, nil, &out); err != nil {
			return "", err
		}
		if out.Declined {
			return s.dice("Quitado. No se volverá a anotar en este proyecto hasta usar restore."), nil
		}
		return s.dice("Quitado."), nil
	case strings.TrimSpace(in.Kind) == "":
		return "", errors.New("«kind» dice en qué ayudó: responder, revisar, documentar, probar, traducir o disenar")
	}
	body := map[string]any{"handle": strings.TrimPrefix(strings.TrimSpace(in.Handle), "@"), "kind": in.Kind}
	if err := s.call(ctx, http.MethodPost, base+"/help-credits", body, nil); err != nil {
		return "", err
	}
	return s.dice("Anotado.") + s.deshacer(s.dice("recognize_help con remove=true lo quita")), nil
}
