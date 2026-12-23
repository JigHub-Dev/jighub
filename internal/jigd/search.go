package jigd

import "context"

// SearchCode es un trozo de código hallado por `search`: ruta, líneas (desde 1) y un fragmento.
type SearchCode struct {
	Path    string   `json:"path"`
	Start   int      `json:"start"`
	End     int      `json:"end"`
	Score   float64  `json:"score"`
	Snippet []string `json:"snippet"`
}

// SearchChange es un cambio hallado por `search` (por su motivo, tarea o notas).
type SearchChange struct {
	Tx         uint64  `json:"tx"`
	Agent      string  `json:"agent"`
	Motive     string  `json:"motive"`
	Task       string  `json:"task"`
	Score      float64 `json:"score"`
	TimeUnixMs int64   `json:"time_unix_ms"`
}

// SearchResult es la respuesta de `search`. Engine.Semantic dice si respondió por significado o solo por palabras.
type SearchResult struct {
	Code    []SearchCode   `json:"code"`
	Changes []SearchChange `json:"changes"`
	Engine  struct {
		ID       string `json:"id"`
		Note     string `json:"note"`
		Semantic bool   `json:"semantic"`
	} `json:"engine"`
	Index struct {
		State string `json:"state"`
		Rows  int    `json:"rows"`
		Tip   uint64 `json:"tip"`
	} `json:"index"`
	Mode  string `json:"mode"`
	Query string `json:"query"`
}

// Search busca en la punta del tronco. mode es "", "code" o "changes" (vacío trae las dos listas); n es cuántos por lista.
// jig ya sabe buscar por significado cuando tiene el modelo instalado y por palabras si no (Engine.Semantic lo dice).
func (c *Client) Search(ctx context.Context, project, query, mode string, n int) (SearchResult, error) {
	args := map[string]any{"project": project, "query": query, "n": n}
	if mode != "" {
		args["mode"] = mode
	}
	var out SearchResult
	if err := c.Call(ctx, "search", args, &out); err != nil {
		return out, err
	}
	return out, c.dropSearchFiller(ctx, project, &out)
}
