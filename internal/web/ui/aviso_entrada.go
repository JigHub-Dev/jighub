package ui

import "context"

type signInNoticeKey struct{}

// WithSignInNotice deja en el contexto cómo leer el aviso de la pantalla de entrada: solo lo pregunta la página que lo pinta.
func WithSignInNotice(ctx context.Context, read func(context.Context) []string) context.Context {
	return context.WithValue(ctx, signInNoticeKey{}, read)
}

func signInNoticeLines(ctx context.Context) []string {
	if read, ok := ctx.Value(signInNoticeKey{}).(func(context.Context) []string); ok {
		return read(ctx)
	}
	return nil
}
