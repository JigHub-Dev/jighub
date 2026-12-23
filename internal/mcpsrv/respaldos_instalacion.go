package mcpsrv

// El estado de los respaldos y pedir uno: /api/v1/instance/backups. Solo para la persona que administra la instalación.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceBackupTools(srv *mcp.Server, s *session) {
	add(srv, "instance_backups", "Respaldos de la instalación", "Cuándo fue el último respaldo completo, si se comprobó y qué va mal. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceBackups)
	add(srv, "request_instance_backup", "Pedir un respaldo", "Pide un respaldo de toda la instalación ahora; empieza en un minuto como mucho. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.requestInstanceBackup)
}

type instanceBackupsIn struct{}

func (s *session) backupsCall(ctx context.Context, method string) (string, error) {
	var out struct {
		Known         bool     `json:"known"`
		LastSuccess   string   `json:"last_success_at"`
		Size          string   `json:"size"`
		Verified      bool     `json:"verified"`
		Late          bool     `json:"late"`
		Failed        bool     `json:"failed"`
		OffsiteFailed bool     `json:"offsite_failed"`
		RestoreFailed bool     `json:"restore_failed"`
		RestoreOK     string   `json:"last_restore_test_at"`
		VerifiedAt    string   `json:"last_verification_at"`
		VerifiedOK    bool     `json:"last_verification_ok"`
		VerifyError   string   `json:"last_verification_error"`
		Notes         []string `json:"notes"`
		CanRequest    bool     `json:"can_request"`
	}
	if err := s.call(ctx, method, "/api/v1/instance/backups", nil, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if !out.Known {
		t.line("Este despliegue no dice nada de sus respaldos.")
		return t.finish(), nil
	}
	t.line("Último respaldo completo: %q (%s, comprobado=%v). Última restauración de prueba buena: %q.", out.LastSuccess, out.Size, out.Verified, out.RestoreOK)
	t.line("Atrasado=%v, intento fallido=%v, copia externa fallida=%v, restauración de prueba fallida=%v, se puede pedir=%v.",
		out.Late, out.Failed, out.OffsiteFailed, out.RestoreFailed, out.CanRequest)
	switch {
	case out.VerifiedAt == "":
	case out.VerifiedOK:
		t.line("Última verificación del respaldo: %q, salió bien.", out.VerifiedAt)
	default:
		t.line("Última verificación del respaldo: %q, NO salió bien: %q.", out.VerifiedAt, out.VerifyError)
	}
	for _, n := range out.Notes {
		t.line("%s", n)
	}
	return t.finish(), nil
}

func (s *session) instanceBackups(ctx context.Context, _ instanceBackupsIn) (string, error) {
	return s.backupsCall(ctx, http.MethodGet)
}

func (s *session) requestInstanceBackup(ctx context.Context, _ instanceBackupsIn) (string, error) {
	return s.backupsCall(ctx, http.MethodPost)
}
