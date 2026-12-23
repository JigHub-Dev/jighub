package web

import (
	"context"
	"log/slog"

	"jighub/internal/avisoentrada"
)

// signInNotice son los párrafos del aviso de la pantalla de entrada (ui.SignInNotice). Si no se puede leer, la entrada
// sigue funcionando sin él.
func (s *Server) signInNotice(ctx context.Context) []string {
	text, err := avisoentrada.Read(ctx, s.q)
	if err != nil {
		slog.ErrorContext(ctx, "aviso de la pantalla de entrada", "error", err)
		return nil
	}
	return avisoentrada.Paragraphs(text)
}
