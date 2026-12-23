package mcpsrv

// Mantenimiento de la instalación: /api/v1/instance/maintenance. Solo para la persona que la administra.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceMaintenance(srv *mcp.Server, s *session) {
	add(srv, "instance_maintenance", "Ver el mantenimiento", "Si la instalación está en solo lectura y con qué aviso. Solo para la persona que la administra.", true, s.instanceMaintenance)
	add(srv, "set_instance_maintenance", "Poner o quitar el mantenimiento", "on=true deja TODA la instalación en solo lectura (tampoco jig); false la devuelve. Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.setInstanceMaintenance)
}

type instanceMaintenanceIn struct{}

type setInstanceMaintenanceIn struct {
	On      bool   `json:"on" jsonschema:"true pone la instalación en solo lectura; false la quita"`
	Message string `json:"message,omitempty" jsonschema:"aviso que ven las personas y los clientes (con on true)"`
}

type maintenanceState struct {
	On      bool   `json:"on"`
	Message string `json:"message"`
}

func (s *session) instanceMaintenance(ctx context.Context, _ instanceMaintenanceIn) (string, error) {
	var out maintenanceState
	if err := s.get(ctx, "/api/v1/instance/maintenance", &out); err != nil {
		return "", err
	}
	return maintenanceText(ctx, out), nil
}

func (s *session) setInstanceMaintenance(ctx context.Context, in setInstanceMaintenanceIn) (string, error) {
	var out maintenanceState
	var err error
	if in.On {
		err = s.call(ctx, http.MethodPut, "/api/v1/instance/maintenance", map[string]string{"message": in.Message}, &out)
	} else {
		err = s.call(ctx, http.MethodDelete, "/api/v1/instance/maintenance", nil, &out)
	}
	if err != nil {
		return "", err
	}
	return maintenanceText(ctx, out), nil
}

func maintenanceText(ctx context.Context, m maintenanceState) string {
	t := newText(ctx, textInput{})
	if m.On {
		t.line("Mantenimiento ENCENDIDO (solo lectura). Aviso: %s", m.Message)
	} else {
		t.line("Mantenimiento apagado.")
	}
	return t.finish()
}
