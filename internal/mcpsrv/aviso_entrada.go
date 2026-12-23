package mcpsrv

// El aviso de la pantalla de entrada: /api/v1/instance/signin-notice. Solo para la persona que administra la instalación.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerSignInNoticeTools(srv *mcp.Server, s *session) {
	add(srv, "instance_signin_notice", "Aviso de la entrada", "El aviso de uso o las condiciones que se enseñan en la pantalla de entrada. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.signInNoticeRead)
	add(srv, "set_instance_signin_notice", "Poner el aviso de la entrada", "Pone el aviso de la pantalla de entrada (text vacío lo quita). Lo ve cualquiera sin entrar: nada personal ni interno. Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.signInNoticeSet)
}

type signInNoticeReadIn struct{}

type signInNoticeSetIn struct {
	Text string `json:"text" jsonschema:"texto del aviso, hasta 2000 caracteres; vacío lo quita"`
}

type signInNoticeOut struct {
	Text string `json:"text"`
}

func (s *session) signInNoticeRead(ctx context.Context, _ signInNoticeReadIn) (string, error) {
	var out signInNoticeOut
	if err := s.get(ctx, "/api/v1/instance/signin-notice", &out); err != nil {
		return "", err
	}
	return signInNoticeText(ctx, out), nil
}

func (s *session) signInNoticeSet(ctx context.Context, in signInNoticeSetIn) (string, error) {
	var out signInNoticeOut
	if err := s.call(ctx, http.MethodPut, "/api/v1/instance/signin-notice", map[string]string{"text": in.Text}, &out); err != nil {
		return "", err
	}
	return signInNoticeText(ctx, out), nil
}

func signInNoticeText(ctx context.Context, out signInNoticeOut) string {
	t := newText(ctx, textInput{})
	if out.Text == "" {
		t.line("No hay aviso en la pantalla de entrada.")
	} else {
		t.line("Aviso de la pantalla de entrada: %q", out.Text)
	}
	return t.finish()
}
