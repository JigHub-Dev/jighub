package web

// Lo subido con jig (jig 307) es historia que declara su origen: aquí no se ha probado, pero tampoco es algo pendiente de probar.

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// indexRecord es el registro de jig que se rehace de una fila del índice: lo justo para saber su estado. El índice guarda lo
// declarado como `import`, así que una reversión declarada se reconoce por el @N que deshizo.
func indexRecord(tx int64, kind string, of *int64, declared pgtype.Timestamptz) jigd.Record {
	r := jigd.Record{Tx: uint64(tx), Kind: jigd.Kind{Type: kind, Of: ofPtr(of)}}
	if declared.Valid {
		r.DeclaredOrigin = &jigd.DeclaredOrigin{}
		if of != nil {
			r.Kind.Type = "revert"
		}
	}
	return r
}

// undeclaredPending quita de `reported`, lo que jig cuenta sin cubrir por encima de @cover, lo que es declarado; devuelve también
// cuántos declarados hay ahí. Nunca sube la cuenta de jig, así que no resta dos veces si jig ya los deja fuera. Solo vale en el
// tronco principal, que es el del índice.
func (s *Server) undeclaredPending(ctx context.Context, project uuid.UUID, tip, cover uint64, reported int) (pending, declared int) {
	if tip <= cover {
		return reported, 0
	}
	n, err := s.q.CountDeclaredAfter(ctx, store.CountDeclaredAfterParams{ProjectID: project, Tx: int64(cover)})
	if err != nil {
		slog.WarnContext(ctx, "web: no se pudo contar lo declarado del índice", "error", err)
		return reported, 0
	}
	if n == 0 {
		return reported, 0
	}
	return min(reported, max(int(tip-cover)-int(n), 0)), int(n)
}
