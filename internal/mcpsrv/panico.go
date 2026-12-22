package mcpsrv

import (
	"context"
	"log/slog"
	"runtime/debug"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/obs"
)

// Panics cuenta los pánicos parados en /mcp, por método del protocolo.
var Panics = obs.NewCounterVec("jighub_mcp_panics_total", "Pánicos parados en /mcp, por método del protocolo.", "method")

func init() {
	Panics.Init("tools/call")
	obs.Default.Register(Panics)
}

// newServer es el servidor de una petición, ya con los pánicos parados.
func newServer(impl *mcp.Implementation, opts *mcp.ServerOptions) *mcp.Server {
	s := mcp.NewServer(impl, opts)
	s.AddReceivingMiddleware(recoverPanics)
	return s
}

// recoverPanics: el SDK atiende cada mensaje en su propia goroutine, fuera del recoverer de la petición, así que un pánico en
// una herramienta tumbaría el proceso.
func recoverPanics(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			tool := ""
			if p, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && p != nil {
				tool = p.Name
			}
			Panics.Inc(method)
			slog.ErrorContext(ctx, "pánico en /mcp", "método", method, "herramienta", tool, "error", v, "pila", string(debug.Stack()))
			res, err = nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "Algo se rompió en jighub al atender la llamada."}
		}()
		return next(ctx, method, req)
	}
}
