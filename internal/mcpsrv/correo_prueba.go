package mcpsrv

// Correo de prueba: POST /api/v1/instance/mail-test. Solo para la persona que administra la instalación.

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceMailTest(srv *mcp.Server, s *session) {
	add(srv, "instance_mail_test", "Probar el correo", "Prueba el correo de la instalación enviando un mensaje a tu dirección. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.instanceMailTest)
}

type instanceMailTestIn struct{}

func (s *session) instanceMailTest(ctx context.Context, _ instanceMailTestIn) (string, error) {
	var out struct {
		OK      bool `json:"ok"`
		Results []struct {
			State  string `json:"state"`
			Name   string `json:"name"`
			Detail string `json:"detail"`
			Remedy string `json:"remedy"`
		} `json:"results"`
	}
	if err := s.post(ctx, "/api/v1/instance/mail-test", struct{}{}, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if out.OK {
		t.line("%s", s.dice("Enviado a la dirección de tu cuenta."))
	} else {
		t.line("%s", s.dice("El correo no funciona."))
	}
	for _, r := range out.Results {
		t.line("- %s %s: %s", enClaro(r.State), r.Name, r.Detail)
		if r.Remedy != "" {
			t.line(s.dice("  Arreglo: %s"), r.Remedy)
		}
	}
	if !out.OK {
		return "", errors.New(t.finish())
	}
	return t.finish(), nil
}
