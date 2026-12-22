package jigd

import "context"

// LogQuery es una consulta de `log` con filtros que se combinan y cursor (la consulta combinada de P4.4 de jig). Sirve para lo
// que el índice de jighub no sabe (rutas) y para la historia de un tronco que no es `principal` (`WithTrunk`).
type LogQuery struct {
	// Path es un archivo. jig no filtra por carpeta (C8 de docs/PETICIONES-A-JIG.md).
	Path  string
	Agent string
	// Kind es land, revert o import.
	Kind string
	// Since deja solo lo posterior: "2h", "3d", "@N" o milisegundos.
	Since string
	// Until deja solo hasta ahí, con los mismos formatos que Since.
	Until string
	// Human es la persona detrás del cambio, exacta.
	Human string
	// To es el último @N que entra (incluido); 0 es la punta.
	To uint64
	// Before es el cursor: solo los @N menores que este; 0 no limita.
	Before uint64
	Limit  int
}

// LogPage es una página de `log`: los registros del más nuevo al más viejo y, si hay más, el cursor de la siguiente.
type LogPage struct {
	LogResult
	More       bool    `json:"more"`
	NextBefore *uint64 `json:"next_before"`
}

// LogQuery pide hasta q.Limit registros que cumplen los filtros de q, del más nuevo al más viejo.
func (c *Client) LogQuery(ctx context.Context, project string, q LogQuery) (LogPage, error) {
	args := map[string]any{"project": project, "limit": q.Limit, "order": "desc"}
	for k, v := range map[string]string{"path": q.Path, "agent": q.Agent, "kind": q.Kind, "since": q.Since, "until": q.Until, "human": q.Human} {
		if v != "" {
			args[k] = v
		}
	}
	if q.To > 0 {
		args["to"] = q.To
	}
	if q.Before > 0 {
		args["before"] = q.Before
	}
	var out LogPage
	err := c.Call(ctx, "log", args, &out)
	return out, err
}
