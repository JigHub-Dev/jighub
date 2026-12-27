package mcpsrv

// La lista de herramientas solo depende de la versión, de la configuración y del filtro de la conexión, y prepararla es
// registrar todas y volver a serializar sus esquemas. Se hace una vez por filtro; lo demás de la respuesta (el id, la
// versión del protocolo, la paginación) lo sigue poniendo el SDK en cada petición.

import (
	"context"
	"encoding/json"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxLists es cuántos filtros distintos se guardan (cada lista ocupa lo que la respuesta, medio mega); pasado el tope, los
// demás se preparan en cada petición, como antes.
const maxLists = 16

type toolLists struct {
	mu   sync.RWMutex
	byID map[string][]*mcp.Tool
}

func (l *toolLists) get(key string) []*mcp.Tool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.byID[key]
}

func (l *toolLists) keep(key string, tools []*mcp.Tool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byID == nil {
		l.byID = map[string][]*mcp.Tool{}
	}
	if len(l.byID) < maxLists {
		l.byID[key] = tools
	}
}

// frozen copia las herramientas con los esquemas ya escritos, para no volver a serializarlos.
func frozen(tools []*mcp.Tool) ([]*mcp.Tool, error) {
	out := make([]*mcp.Tool, len(tools))
	for i, t := range tools {
		c := *t
		in, err := json.Marshal(t.InputSchema)
		if err != nil {
			return nil, err
		}
		c.InputSchema = json.RawMessage(in)
		if t.OutputSchema != nil {
			o, err := json.Marshal(t.OutputSchema)
			if err != nil {
				return nil, err
			}
			c.OutputSchema = json.RawMessage(o)
		}
		out[i] = &c
	}
	return out, nil
}

// serve pone en la respuesta de tools/list la lista guardada; sin ella (ready nil), guarda la que acaba de salir.
func (l *toolLists) serve(key string, ready []*mcp.Tool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			list, ok := res.(*mcp.ListToolsResult)
			if err != nil || !ok || list == nil {
				return res, err
			}
			if ready != nil {
				list.Tools = ready
			} else if list.NextCursor == "" { // en varias páginas no se guarda
				if f, ferr := frozen(list.Tools); ferr == nil {
					l.keep(key, f)
				}
			}
			return list, nil
		}
	}
}

// firstPage dice si el mensaje pide la lista de herramientas desde el principio. Las claves se miran tal cual, como neededTool.
func firstPage(body []byte) bool {
	if len(body) > bigMessage {
		return false
	}
	var msg, params map[string]json.RawMessage
	var method, cursor string
	if json.Unmarshal(body, &msg) != nil || json.Unmarshal(msg["method"], &method) != nil || method != "tools/list" {
		return false
	}
	if raw, ok := msg["params"]; ok && json.Unmarshal(raw, &params) != nil {
		return false
	}
	if raw, ok := params["cursor"]; ok && (json.Unmarshal(raw, &cursor) != nil || cursor != "") {
		return false
	}
	return true
}
