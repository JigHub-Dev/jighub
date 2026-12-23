package obs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
)

// RequestIDHeader es la cabecera que lleva el identificador de petición: entra del cliente o del proxy, sale en la respuesta
// y viaja hacia jigd.
const RequestIDHeader = "X-Request-Id"

type requestIDKey struct{}

// NewRequestID genera un identificador nuevo: 16 bytes aleatorios en hexadecimal.
func NewRequestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ValidRequestID dice si un identificador entrante se puede aceptar: de 8 a 64 caracteres de [A-Za-z0-9._:-]. Lo demás
// (saltos de línea, comillas, textos largos) se descarta para que nadie pueda inyectar nada en los registros.
func ValidRequestID(s string) bool {
	if len(s) < 8 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == ':', c == '-':
		default:
			return false
		}
	}
	return true
}

// WithRequestID guarda el identificador en el contexto.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestID devuelve el identificador de petición del contexto, o "".
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// WithRequestIDMiddleware da a cada petición su identificador (el entrante si es válido, si no uno nuevo), lo pone en la
// cabecera de la respuesta y en el contexto, de donde lo toman el registro (NewLogger) y el cliente de jigd.
func WithRequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(RequestIDHeader)
		if !ValidRequestID(id) {
			id = NewRequestID()
		}
		w.Header().Set(RequestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(WithRequestID(r.Context(), id)))
	})
}

// ctxHandler tapa los secretos de las direcciones (tapar.go) y añade `request_id` a todo registro hecho con un contexto que lo
// lleve (slog.InfoContext y similares).
type ctxHandler struct{ slog.Handler }

func (h ctxHandler) Handle(ctx context.Context, r slog.Record) error {
	clean := slog.NewRecord(r.Time, r.Level, Redact(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		clean.AddAttrs(redactAttr(a))
		return true
	})
	if id := RequestID(ctx); id != "" {
		clean.AddAttrs(slog.String("request_id", id))
	}
	recent.anota(clean.Level, clean.Message, clean.Time)
	return h.Handler.Handle(ctx, clean)
}

func (h ctxHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return ctxHandler{h.Handler.WithAttrs(redactAttrs(a))}
}
func (h ctxHandler) WithGroup(n string) slog.Handler { return ctxHandler{h.Handler.WithGroup(n)} }
