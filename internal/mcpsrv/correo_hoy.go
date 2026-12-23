package mcpsrv

// La suscripción al resumen de «Hoy» por correo, en MCP: las mismas rutas de la API, con sus permisos.

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type todayEmailInput struct {
	Frequency string    `json:"frequency,omitempty" jsonschema:"nunca, dia o semana"`
	Hour      *int      `json:"hour,omitempty" jsonschema:"a qué hora llega, de 0 a 23, en su zona horaria"`
	Timezone  *string   `json:"timezone,omitempty" jsonschema:"zona horaria IANA, como America/Bogota"`
	Projects  *[]string `json:"projects,omitempty" jsonschema:"de qué proyectos («org/proyecto»); lista vacía: todos los suyos"`
}

func registerTodayEmail(srv *mcp.Server, s *session) {
	add(srv, "today_email", "Resumen de Hoy por correo", "Frecuencia y hora del correo de resumen; sin argumentos lo dice, con ellos lo cambia (solo la persona, con user.notifications).", false, s.todayEmail)
}

func (s *session) todayEmail(ctx context.Context, in todayEmailInput) (string, error) {
	var out struct {
		Frequency   string   `json:"frequency"`
		Hour        int      `json:"hour"`
		Timezone    string   `json:"timezone"`
		AllProjects bool     `json:"all_projects"`
		Projects    []string `json:"projects"`
	}
	const path = "/api/v1/user/today/email"
	if in.Frequency == "" && in.Hour == nil && in.Timezone == nil && in.Projects == nil {
		if err := s.get(ctx, path, &out); err != nil {
			return "", err
		}
	} else {
		body := map[string]any{}
		if in.Frequency != "" {
			body["frequency"] = in.Frequency
		}
		if in.Hour != nil {
			body["hour"] = *in.Hour
		}
		if in.Timezone != nil {
			body["timezone"] = *in.Timezone
		}
		if in.Projects != nil {
			body["projects"] = *in.Projects
		}
		if err := s.call(ctx, http.MethodPut, path, body, &out); err != nil {
			return "", err
		}
	}
	every := "nunca"
	switch out.Frequency {
	case "dia":
		every = "cada día"
	case "semana":
		every = "cada semana"
	}
	which := "todos sus proyectos"
	if !out.AllProjects {
		which = "solo los elegidos: " + strings.Join(out.Projects, ", ")
		if len(out.Projects) == 0 {
			which = "solo los elegidos, que este token no puede leer"
		}
	}
	return fmt.Sprintf("Resumen de Hoy por correo: %s, a partir de las %02d:00 (%s), %s.", every, out.Hour, out.Timezone, which), nil
}
