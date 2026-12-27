package mcpsrv

// Los errores propios de /mcp, en el idioma de quien llama: el de su cuenta; sin elegir, el que pida con Accept-Language; si no
// dice nada, español, como en la API.

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/tokens"
)

// languageFor es el idioma de pr, que pidió accept. Sin Deps.Language solo cuenta lo que pide la petición.
func (d *Deps) languageFor(ctx context.Context, pr tokens.Principal, accept string) idioma.Lengua {
	if d.Language != nil && !pr.Actor.IsAnonymous() {
		return d.Language(ctx, pr, accept)
	}
	if accept == "" {
		return idioma.ES
	}
	return idioma.DelNavegador("", accept)
}

// lang es el idioma de quien llama. Se mira una sola vez, y solo si hay un error que escribir.
func (s *session) lang() idioma.Lengua {
	s.langOnce.Do(func() {
		ctx := s.req
		if ctx == nil {
			ctx = context.Background()
		}
		s.language = s.d.languageFor(context.WithoutCancel(ctx), s.c.pr, s.accept)
	})
	return s.language
}

// speak pasa el error de una herramienta, o de cualquier otra petición, al idioma de quien llama. Los recados, que van detrás
// del error y son texto de una persona, no se tocan.
func (s *session) speak(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		if err != nil {
			var rpc *jsonrpc.Error
			if errors.As(err, &rpc) {
				if out := textos.ErrorDeMCP(s.lang(), rpc.Message); out != rpc.Message {
					said := *rpc
					said.Message = out
					return res, &said
				}
			} else if out := textos.ErrorDeMCP(s.lang(), err.Error()); out != err.Error() {
				return res, errors.New(out)
			}
			return res, err
		}
		if out, ok := res.(*mcp.CallToolResult); ok && out != nil && out.IsError && len(out.Content) > 0 {
			if said, ok := out.Content[0].(*mcp.TextContent); ok {
				said.Text = textos.ErrorDeMCP(s.lang(), said.Text)
			}
		}
		return res, err
	}
}

// spoken es el escritor de los errores que /mcp contesta antes de llegar al protocolo: fail los dice en lang.
type spoken struct {
	http.ResponseWriter
	lang func() idioma.Lengua
}

// said es msg como hay que escribirlo en w.
func said(w http.ResponseWriter, msg string) string {
	if s, ok := w.(*spoken); ok {
		return textos.ErrorDeMCP(s.lang(), msg)
	}
	return msg
}
