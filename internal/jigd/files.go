package jigd

import "context"

// ReadHead lee como mucho n bytes (hasta 4 MiB) del principio de un archivo de @tx, en línea, para mostrar el comienzo de uno muy grande.
func (c *Client) ReadHead(ctx context.Context, project string, tx uint64, path string, n int64) ([]byte, CatInfo, error) {
	ch, b, err := c.catInline(ctx, project, tx, path, 0, min(n, inlineChunk))
	return b, ch.CatInfo, err
}
