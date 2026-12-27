package mcpsrv

// discussion_inactivity: los plazos del cierre de discusiones sin actividad (GET y PUT …/discussion-inactivity).

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type discussionInactivityInput struct {
	Project   string `json:"project" jsonschema:"organización/proyecto"`
	Days      *int   `json:"days,omitempty" jsonschema:"para cambiarlo: días sin actividad antes del aviso (7 a 365); 0 lo apaga. Solo lo cambia una persona"`
	CloseDays int    `json:"close_days,omitempty" jsonschema:"con days: días más tras el aviso antes de cerrar (1 a 365); por defecto 14"`
}

func registerDiscussionInactivity(srv *mcp.Server, s *session) {
	add(srv, "discussion_inactivity", "Cierre de discusiones sin actividad", "Los plazos con que un proyecto avisa y cierra como desactualizadas las discusiones sin actividad (apagado si no se ha puesto). Sin days solo los dice; con days los cambia, que es cosa de una persona que mantiene el proyecto y solo si te lo pidieron.", false, s.discussionInactivity)
}

func (s *session) discussionInactivity(ctx context.Context, in discussionInactivityInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/discussion-inactivity"
	var d struct {
		Enabled   bool `json:"enabled"`
		Days      int  `json:"days"`
		CloseDays int  `json:"close_days"`
	}
	if in.Days == nil {
		err = s.get(ctx, path, &d)
	} else {
		err = s.call(ctx, http.MethodPut, path, map[string]int{"days": *in.Days, "close_days": in.CloseDays}, &d)
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if !d.Enabled {
		t.line("%s", s.dice("Apagado: las discusiones sin actividad no se cierran solas."))
	} else {
		t.line(s.dice("Aviso a los %d días sin actividad; se cierra como desactualizada %d días después si nadie escribe."), d.Days, d.CloseDays)
	}
	return t.finish(), nil
}
