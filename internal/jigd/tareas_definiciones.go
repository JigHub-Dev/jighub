package jigd

import (
	"context"

	"jighub/internal/scope"
)

// Las definiciones de tareas (docs/PETICIONES-A-JIG.md, «Tareas bajo demanda», T1b). `task_list` es una lectura del proyecto: jig
// lee el `jig.toml` y devuelve cada tabla `[tasks.<nombre>]` entera, con las claves que solo usa jighub. Con un jig que no la
// conoce, la llamada contesta CodeOutdated.
func init() {
	readOnlyOps["task_list"] = true
	opScopes["task_list"] = opScope{class: scope.Read}
}

// TaskList es lo que contesta `task_list`.
type TaskList struct {
	Tx    uint64      `json:"tx"`
	Tasks []TaskTable `json:"tasks"`
}

// TaskTable es una tabla `[tasks.<nombre>]` tal como está escrita, en JSON.
type TaskTable struct {
	Name  string         `json:"name"`
	Table map[string]any `json:"table"`
}

// TaskList lee las tareas del proyecto en tx (0: la punta).
func (c *Client) TaskList(ctx context.Context, project string, tx uint64) (TaskList, error) {
	args := map[string]any{"project": project}
	if tx > 0 {
		args["tx"] = tx
	}
	var out TaskList
	err := c.Call(ctx, "task_list", args, &out)
	return out, err
}
