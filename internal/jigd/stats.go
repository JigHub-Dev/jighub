package jigd

import "context"

// Estadísticas, tropiezos y carpetas compartidas de jig (docs/PROTOCOLO.md de jig: `stats`, `cuts`, `cuts_resolve`,
// `authorship`). Las tasas, el agrupado de errores y quién escribió cada archivo los calcula jig; jighub solo los enseña.
func init() {
	for _, op := range []string{"stats", "cuts", "authorship"} {
		readOnlyOps[op] = true
	}
	writeOps["cuts_resolve"] = true
}

// StatsWindow son los cambios de una ventana de tiempo. Rate es nil cuando no entró ninguno.
type StatsWindow struct {
	Entered  int      `json:"entered"`
	Reverted int      `json:"reverted"`
	Rate     *float64 `json:"rate"`
}

// StatsGroup es un agente o un modelo en el tramo pedido.
type StatsGroup struct {
	Key       string      `json:"key"`
	Entered   int         `json:"entered"`
	Reverted  int         `json:"reverted"`
	Rate      *float64    `json:"rate"`
	Incidents int         `json:"incidents"`
	Reapplied int         `json:"reapplied"`
	LastMs    int64       `json:"last_ms"`
	Recent    StatsWindow `json:"recent"`
	Previous  StatsWindow `json:"previous"`
	Trend     struct {
		Delta     *float64 `json:"delta"`
		Direction string   `json:"direction"` // up (más reversiones), down, flat o insufficient
	} `json:"trend"`
}

// Stats es la respuesta de `stats` agrupada por agente y modelo.
type Stats struct {
	Totals struct {
		Entered   int      `json:"entered"`
		Reverted  int      `json:"reverted"`
		Rate      *float64 `json:"rate"`
		Incidents int      `json:"incidents"`
		Reapplied int      `json:"reapplied"`
	} `json:"totals"`
	IncidentsKnown int `json:"incidents_known"`
	Tables         map[string]struct {
		Groups      []StatsGroup `json:"groups"`
		TotalGroups int          `json:"total_groups"`
	} `json:"tables"`
}

// Stats pide la reversión por agente y modelo desde `since` (`7d`, `30d`…; vacío = toda la historia).
func (c *Client) Stats(ctx context.Context, project, since string) (Stats, error) {
	args := map[string]any{"project": project, "by": "agent,model"}
	if since != "" {
		args["since"] = since
	}
	var out Stats
	err := c.Call(ctx, "stats", args, &out)
	return out, err
}

// CutExample es una de las veces que se dio un tropiezo.
type CutExample struct {
	Agent   *string `json:"agent"`
	Message string  `json:"message"`
	Project *string `json:"project"`
	Ms      int64   `json:"ms"`
}

// CutResolved dice qué cambio arregló un tropiezo.
type CutResolved struct {
	Tx      uint64  `json:"tx"`
	Project *string `json:"project"`
	Ms      int64   `json:"ms"`
	Agent   *string `json:"agent"`
	Note    *string `json:"note"`
}

// Cut es un tropiezo: errores de los agentes agrupados por operación, código y mensaje.
type Cut struct {
	ID            string         `json:"id"`
	Op            string         `json:"op"`
	Code          string         `json:"code"`
	Message       string         `json:"message"`
	Count         int            `json:"count"`
	FirstMs       int64          `json:"first_ms"`
	LastMs        int64          `json:"last_ms"`
	State         string         `json:"state"` // abierto, resuelto o reabierto
	SinceResolved int            `json:"since_resolved"`
	Resolved      *CutResolved   `json:"resolved"`
	Projects      map[string]int `json:"projects"`
	// Agents cuenta a quién le pasó, sumando todos los proyectos ("?" si no se sabe).
	Agents []struct {
		Agent string `json:"agent"`
		Count int    `json:"count"`
	} `json:"agents"`
	Examples []CutExample `json:"examples"`
}

// Cuts lista los tropiezos de un proyecto (state: open, resolved o all), el más repetido primero. Con `id` devuelve solo ese, con
// todos sus ejemplos.
func (c *Client) Cuts(ctx context.Context, project, state, id string) ([]Cut, int, error) {
	args := map[string]any{"project": project, "state": state, "limit": 50}
	if id != "" {
		args["id"], args["state"] = id, "all"
	}
	var out struct {
		Cuts  []Cut `json:"cuts"`
		Total int   `json:"total"`
	}
	err := c.Call(ctx, "cuts", args, &out)
	return out.Cuts, out.Total, err
}

// ResolveCut marca un tropiezo como resuelto por el cambio `tx` del proyecto, o lo reabre (reopen).
func (c *Client) ResolveCut(ctx context.Context, project, id string, tx uint64, note, by string, reopen bool) error {
	args := map[string]any{"project": project, "id": id, "agent": by}
	if reopen {
		args["reopen"] = true
	} else {
		args["tx"] = tx
		if note != "" {
			args["note"] = note
		}
	}
	return c.Call(ctx, "cuts_resolve", args, nil)
}

// AuthoredFile es un archivo del borrador de una carpeta compartida y qué agente lo escribió.
type AuthoredFile struct {
	Path   string   `json:"path"`
	Owner  string   `json:"owner"`
	Task   *string  `json:"task"`
	Agents []string `json:"agents"`
	Shared bool     `json:"shared"`
}

// Authorship dice quién escribió cada archivo de una carpeta en modo compartido (vacío en una carpeta de un solo agente).
func (c *Client) Authorship(ctx context.Context, project, folder string) ([]AuthoredFile, error) {
	var out struct {
		Files []AuthoredFile `json:"files"`
	}
	err := c.Call(ctx, "authorship", map[string]any{"project": project, "folder": folder, "action": "list"}, &out)
	return out.Files, err
}
