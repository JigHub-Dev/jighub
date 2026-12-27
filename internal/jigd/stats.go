package jigd

import (
	"context"
	"errors"
)

// Estadísticas y tropiezos de jig (docs/PROTOCOLO.md de jig: `stats`, `cuts`, `cuts_resolve`). Las tasas y el agrupado de errores
// los calcula jig; jighub solo los enseña.
func init() {
	for _, op := range []string{"stats", "cuts"} {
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

// OnlyIn dice si el tropiezo se dio entero en ese proyecto. Por red, con el alcance de un proyecto, jig solo deja marcar esos.
func (c Cut) OnlyIn(project string) bool {
	return len(c.Projects) == 1 && c.Projects[project] == c.Count
}

// Nameless dice si a nadie con nombre le ha pasado: son las lecturas sin agente, como las de jighub al buscar un archivo que
// el proyecto puede no tener (CODEOWNERS, .editorconfig), y no dejan a ningún agente atascado.
func (c Cut) Nameless() bool {
	for _, a := range c.Agents {
		if a.Agent != "?" && a.Agent != "" {
			return false
		}
	}
	return len(c.Agents) > 0
}

// CutsRefused dice si jig se negó a entregar o cambiar los tropiezos con ese permiso (desde `@194` los pide con alcance global).
func CutsRefused(err error) bool {
	var je *Error
	return errors.As(err, &je) && (je.Code == "Forbidden" || je.Code == "Unauthorized" || je.Code == CodeOutdated)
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

// PastTip dice si tx pasa de la punta del proyecto. Se mira antes de pedirle a jig algo sobre un número escrito a mano: cada
// petición que rechaza queda anotada como tropiezo. Sin saber la punta, false: que conteste jig.
func (c *Client) PastTip(ctx context.Context, project string, tx uint64) bool {
	res, err := c.Log(ctx, project, 0, 0, 1)
	return err == nil && res.Tip > 0 && tx > res.Tip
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
