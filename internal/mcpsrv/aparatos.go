package mcpsrv

// Sesiones y aparatos de la cuenta del token. Todo lo decide /api/v1.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type noSessionsInput struct{}

type closeSessionInput struct {
	Kind string `json:"kind" jsonschema:"web, jh, jig, aplicacion o token, como lo da my_sessions"`
	ID   string `json:"id" jsonschema:"id que da my_sessions"`
}

type closeAllSessionsInput struct {
	Account string `json:"account,omitempty" jsonschema:"agente a tu cargo; vacío: la cuenta del token"`
}

var sessionKinds = []string{"web", "jh", "jig", "aplicacion", "token"}

func registerAccountSessions(srv *mcp.Server, s *session) {
	add(srv, "my_sessions", "Sesiones y aparatos", "Sesiones, aplicaciones y tokens de la cuenta, con su último uso. Una persona necesita account.sessions.", true, s.mySessions)
	add(srv, "close_session", "Cerrar una sesión", "Cierra una sesión o credencial de las que da my_sessions. Cierra solo si te lo pidieron o si no la reconoces.", false, s.closeSession)
	add(srv, "close_all_sessions", "Cerrar todas las sesiones", "Cierra todo lo de una cuenta menos la credencial de esta conexión. Cierra solo si te lo pidieron: la CI, los scripts y los agentes que usen esos tokens dejan de funcionar.", false, s.closeAllSessions)
}

func (s *session) mySessions(ctx context.Context, _ noSessionsInput) (string, error) {
	var out json.RawMessage
	if err := s.get(ctx, "/api/v1/user/sessions", &out); err != nil {
		return "", err
	}
	return string(out), nil
}

func (s *session) closeSession(ctx context.Context, in closeSessionInput) (string, error) {
	kind, id := strings.TrimSpace(in.Kind), strings.TrimSpace(in.ID)
	if !slices.Contains(sessionKinds, kind) {
		return "", errors.New("«kind» es web, jh, jig, aplicacion o token")
	}
	if _, err := uuid.Parse(id); err != nil {
		return "", errors.New("«id» es el que da my_sessions")
	}
	if err := s.call(ctx, http.MethodDelete, "/api/v1/user/sessions/"+url.PathEscape(kind)+"/"+url.PathEscape(id), nil, nil); err != nil {
		return "", err
	}
	if s.c.pr.Actor.IsHuman() {
		return s.dice("Cerrada. Eso no para a tus agentes: los tokens que no cierres siguen activos (se paran en /ajustes/agentes)."), nil
	}
	return s.dice("Cerrada."), nil
}

func (s *session) closeAllSessions(ctx context.Context, in closeAllSessionsInput) (string, error) {
	var got struct {
		Closed int    `json:"closed"`
		Note   string `json:"note"`
	}
	if err := s.post(ctx, "/api/v1/user/sessions/close-all", in, &got); err != nil {
		return "", err
	}
	return strings.TrimSpace(fmt.Sprintf("Cerradas: %d. %s", got.Closed, got.Note)), nil
}
