package web

// La prueba de un cambio (vrevision/prueba.templ): lo que escribió quien lo hizo y lo que dejó en ese @N. Quien llama ya
// comprobó que se puede ver el proyecto; cómo se comprobó lo pone él, de lo que ya leyó (vrevision.ComprobadoDe).

import (
	"context"
	"log/slog"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/issues"
	"jighub/internal/secciones"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// leerPrueba nunca devuelve nil. Sus consultas viajan con las de quien lo llame dentro de db.Juntas.
func (s *Server) leerPrueba(ctx context.Context, ref vbase.ProjectRef, tx uint64) *vrevision.PruebaCambio {
	v := &vrevision.PruebaCambio{}
	if ref.Trunk != "" { // la prueba y lo dejado se anclan a los @N de principal
		return v
	}
	p := convProject(ref)
	var proofs map[uint64]issues.Proof
	var files []issues.LeftFile
	err := db.Juntas(ctx,
		func(ctx context.Context) (err error) {
			proofs, err = s.issues.ProofsOnChanges(ctx, p, []int64{int64(tx)})
			return
		},
		func(ctx context.Context) (err error) {
			files, err = s.issues.LeftOnChanges(ctx, p, []int64{int64(tx)})
			return
		},
	)
	if err != nil {
		slog.WarnContext(ctx, "cambio: prueba sin leer", "proyecto", p.Slug, "error", err)
	}
	var shown map[uuid.UUID]bool
	// La de un issue se apaga con la sección, como en la página de su pedido.
	if x, ok := proofs[tx]; ok && (x.Issue == 0 || !secciones.Off(ref.Project, secciones.Issues)) {
		v.Escrita, shown = s.pruebaVista(ctx, p, x)
		// Que este cambio se deshizo ya lo dice su página arriba; el aviso queda para los otros que cubre.
		v.Escrita.Deshechos = slices.DeleteFunc(v.Escrita.Deshechos, func(c vrevision.PedidoTx) bool { return c.N == tx })
	}
	files = slices.DeleteFunc(files, func(f issues.LeftFile) bool { return shown[f.ID] })
	if v.Dejado, err = s.pedidoLeft(ctx, p, files); err != nil {
		slog.WarnContext(ctx, "cambio: lo dejado sin leer", "proyecto", p.Slug, "error", err)
	}
	return v
}
