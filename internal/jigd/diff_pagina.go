package jigd

import "context"

// DiffPage es una página (alrededor de 1 MiB de texto) del diff de @tx: from es el índice del archivo por el que empieza y Next, el
// de la siguiente (nil en la última). path es un archivo o una carpeta; "" es todo. Para quien recorre muchos diffs seguidos sin
// tenerlos enteros en memoria (DiffAll los junta).
func (c *Client) DiffPage(ctx context.Context, project string, tx uint64, path string, from int) (Diff, error) {
	args := map[string]any{"project": project, "tx": tx, "all": true, "from": from}
	if path != "" {
		args["path"] = path
	}
	var page Diff
	err := c.Call(ctx, "diff", args, &page)
	return page, err
}
