package web

// Quién sale de autor en las listas de cambios: autoria.Firmas, el mismo punto que usan la API, MCP y `jh`. Va junto a
// titleMotives, sobre las filas ya armadas para pintar (nunca sobre lo guardado en la caché de lo leído de jig). Lo que
// decide permisos, topes o auditoría no pasa por aquí.

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) signTrunk(ctx context.Context, project uuid.UUID, rows []vbase.TrunkRow) {
	autoria.Firmar(ctx, s.q, project, rows, func(r *vbase.TrunkRow) uint64 { return r.Tx },
		func(r *vbase.TrunkRow, f autoria.Firma) {
			r.Agent, r.Aparte = f.Autor, textos.ProyectoBaseAAparte(ctx, f.UnidaPor, f.Con, f.AprobadaPorSugerencia)
		})
}

func (s *Server) signHist(ctx context.Context, project uuid.UUID, rows []vcodigo.HistRow) {
	autoria.Firmar(ctx, s.q, project, rows, func(r *vcodigo.HistRow) uint64 { return r.Tx },
		func(r *vcodigo.HistRow, f autoria.Firma) {
			r.Agent, r.Aparte = f.Autor, textos.ProyectoBaseAAparte(ctx, f.UnidaPor, f.Con, f.AprobadaPorSugerencia)
		})
}

func (s *Server) signBlame(ctx context.Context, project uuid.UUID, lines []vbase.BlameLine) {
	autoria.Firmar(ctx, s.q, project, lines, func(l *vbase.BlameLine) uint64 { return l.Tx },
		func(l *vbase.BlameLine, f autoria.Firma) {
			l.Agent, l.Aparte = f.Autor, textos.ProyectoBaseAAparte(ctx, f.UnidaPor, f.Con, f.AprobadaPorSugerencia)
		})
}

func (s *Server) signGlobal(ctx context.Context, project uuid.UUID, rows []vbase.GlobalChangeRow) {
	autoria.Firmar(ctx, s.q, project, rows, func(r *vbase.GlobalChangeRow) uint64 { return r.Tx },
		func(r *vbase.GlobalChangeRow, f autoria.Firma) {
			r.Agent, r.Aparte = f.Autor, textos.ProyectoBaseAAparte(ctx, f.UnidaPor, f.Con, f.AprobadaPorSugerencia)
		})
}

// signWhy firma los «por qué» de símbolos, que dicen quién escribió sin nada al lado.
func (s *Server) signWhy(ctx context.Context, project uuid.UUID, why ...*vcodigo.SymWhy) {
	why = slices.DeleteFunc(why, func(w *vcodigo.SymWhy) bool { return w == nil })
	autoria.Firmar(ctx, s.q, project, why, func(w **vcodigo.SymWhy) uint64 { return (*w).Tx },
		func(w **vcodigo.SymWhy, f autoria.Firma) { (*w).Agent = f.Autor })
}

// signIndex firma lo leído del índice del tronco para pintarlo (solo el nombre). Las filas son una copia de quien llama.
func (s *Server) signIndex(ctx context.Context, project uuid.UUID, rows []store.TrunkIndex) {
	autoria.Firmar(ctx, s.q, project, rows, func(r *store.TrunkIndex) uint64 { return uint64(r.Tx) },
		func(r *store.TrunkIndex, f autoria.Firma) { r.Agent = f.Autor })
}

// signChange pone en la ficha de un @N unido desde una propuesta a quien la propuso, quién la unió y quién más aportó.
func (s *Server) signChange(ctx context.Context, project uuid.UUID, vm *vbase.ChangeVM) {
	one := []*vbase.ChangeVM{vm}
	autoria.Firmar(ctx, s.q, project, one, func(v **vbase.ChangeVM) uint64 { return (*v).Show.Tx },
		func(v **vbase.ChangeVM, f autoria.Firma) {
			(*v).Show.Agent, (*v).Show.MergedBy, (*v).Autoria.Con = f.Autor, nil, f.Con
			(*v).Autoria.AprobadaPorSugerencia = f.AprobadaPorSugerencia
			if f.UnidaPor != "" {
				(*v).Show.MergedBy = &f.UnidaPor
			}
		})
}

// signMotive es el «quién y por qué» de una línea: el título de la propuesta en el motivo y quien la propuso de autor.
func (s *Server) signMotive(ctx context.Context, project uuid.UUID, out *motivoLinea) {
	s.titleMotives(ctx, project, &out.Motive)
	one := []*motivoLinea{out}
	autoria.Firmar(ctx, s.q, project, one, func(m **motivoLinea) uint64 { return (*m).Tx },
		func(m **motivoLinea, f autoria.Firma) { (*m).Agent = f.Autor })
}

// signLast firma varios «último cambio» del mismo proyecto de una vez.
func (s *Server) signLast(ctx context.Context, project uuid.UUID, last ...*vbase.LastChange) {
	last = slices.DeleteFunc(last, func(c *vbase.LastChange) bool { return c == nil })
	autoria.Firmar(ctx, s.q, project, last, func(c **vbase.LastChange) uint64 { return (*c).Tx },
		func(c **vbase.LastChange, f autoria.Firma) {
			(*c).Agent, (*c).Aparte = f.Autor, textos.ProyectoBaseAAparte(ctx, f.UnidaPor, f.Con, f.AprobadaPorSugerencia)
		})
}
