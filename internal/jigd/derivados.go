package jigd

import (
	"context"
	"encoding/json"
	"time"
)

// Derivados (P6) y lectura pública (P11) de jig: `project_copy`, `derivatives`, `project_info` y `project_access`
// (protocolo en `jig cat --project jig docs/PROTOCOLO.md`).
func init() {
	for _, op := range []string{"derivatives", "project_info"} {
		readOnlyOps[op] = true
	}
	// project_copy pide `read` sobre el origen y `all:create`. Cambia el servidor de jig y solo la envía la web de derivar, tras
	// comprobar permisos en jighub. (project_access, de P11, está en acceso.go.)
	writeOps["project_copy"] = true
}

// copyTimeout es el plazo de una copia: con `share_store` en clone o link es casi instantánea, pero `none` copia los bytes.
const copyTimeout = 5 * time.Minute

// CopyOrigin es el `origin.json` de un derivado: de dónde viene y hasta qué @N es el mismo cambio que en el original.
type CopyOrigin struct {
	Project string `json:"project"`
	Trunk   string `json:"trunk"`
	CutTx   int64  `json:"cut_tx"`
	Share   string `json:"share_store"`
	Notes   bool   `json:"notes_copied"`
	Map     struct {
		IdentityThrough int64 `json:"identity_through"`
	} `json:"map"`
}

// ProjectList es la respuesta de `projects`: los proyectos que el cliente puede leer, cuáles son públicos y el origen de cada copia.
type ProjectList struct {
	Projects []string              `json:"projects"`
	Public   []string              `json:"public"`
	Origins  map[string]CopyOrigin `json:"origins"`
}

// ProjectList pide `projects` completo (público y origenes además de los nombres).
func (c *Client) ProjectList(ctx context.Context) (ProjectList, error) {
	var out ProjectList
	err := c.Call(ctx, "projects", nil, &out)
	return out, err
}

// CopyInput es lo que pide `project_copy`.
type CopyInput struct {
	Project string // el origen
	As      string // el nombre del derivado
	Until   uint64 // @N de corte; 0 es la punta
	NoNotes bool
	Agent   string // quién la pide (por el socket; por red es el sub del token)
}

// Copied es el resultado de `project_copy`.
type Copied struct {
	Project string     `json:"project"`
	Origin  CopyOrigin `json:"origin"`
	Tip     uint64     `json:"tip"`
}

// CopyProject copia un proyecto con su historia, notas y manifiestos a un proyecto nuevo del mismo servidor. Todavía solo toma el
// tronco principal (P1). El derivado nace privado y sin verificar.
func (c *Client) CopyProject(ctx context.Context, in CopyInput) (Copied, error) {
	args := map[string]any{"project": in.Project, "as": in.As}
	if in.Until > 0 {
		args["until"] = in.Until
	}
	if in.NoNotes {
		args["no_notes"] = true
	}
	if in.Agent != "" {
		args["agent"] = in.Agent
	}
	var out Copied
	err := c.Call(ctx, "project_copy", args, &out)
	return out, err
}

// Derivative es un proyecto copiado directamente de otro.
type Derivative struct {
	Project string     `json:"project"`
	Origin  CopyOrigin `json:"origin"`
}

// Derivatives lista los proyectos copiados directamente de uno.
func (c *Client) Derivatives(ctx context.Context, project string) ([]Derivative, error) {
	var out struct {
		Derivatives []Derivative `json:"derivatives"`
	}
	err := c.Call(ctx, "derivatives", map[string]any{"project": project}, &out)
	return out.Derivatives, err
}

// Info es la respuesta de `project_info`.
type Info struct {
	Project         string      `json:"project"`
	Tip             uint64      `json:"tip"`
	CreatedUnixMs   int64       `json:"created_unix_ms"`
	ProjectID       string      `json:"project_id"` // identificador que no se reutiliza; vacío con un jig que no lo da
	Public          bool        `json:"public"`
	Origin          *CopyOrigin `json:"origin"`
	Derivatives     []string    `json:"derivatives"`
	SharesStoreWith []string    `json:"shares_store_with"`
	// Scan es la regla `[scan]` ya resuelta (jig 309); la lee internal/reglaclaves. Un jig anterior no la manda.
	Scan json.RawMessage `json:"scan,omitempty"`
}

// ProjectInfo lee la ficha de un proyecto: su origen, sus derivados y si es público.
func (c *Client) ProjectInfo(ctx context.Context, project string) (Info, error) {
	var out Info
	err := c.Call(ctx, "project_info", map[string]any{"project": project}, &out)
	return out, err
}
