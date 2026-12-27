package web

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"jighub/internal/debilitadas"
	"jighub/internal/issues"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// El aviso de pruebas debilitadas (internal/debilitadas). Un @N no cambia, así que se mira una vez y queda en memoria.

// debilesPlazo es lo que la página espera a jig; si no le da, sale sin el aviso.
const debilesPlazo = 4 * time.Second

func (s *Server) debiles(ctx context.Context, ref vbase.ProjectRef, tx uint64, rutas []string) debilitadas.Resultado {
	key := "debiles:" + s.llave(ctx, ref.Project) + ":" + strconv.FormatUint(tx, 10)
	got, err := memo(s.cache, key, forever, func() (debilitadas.Resultado, error) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), debilesPlazo)
		defer cancel()
		return debilitadas.DeCambio(ctx, s.jd, ref.Project.JigdProject, tx, rutas)
	})
	if err != nil {
		slog.WarnContext(ctx, "pruebas debilitadas", "proyecto", ref.Project.Slug, "tx", tx, "error", err)
	}
	return got
}

func debilesVM(ctx context.Context, ref vbase.ProjectRef, tx uint64, avisos []debilitadas.Aviso) []vbase.Debil {
	out := make([]vbase.Debil, 0, len(avisos))
	links := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: tx}
	for _, a := range avisos {
		d := vbase.Debil{Prueba: a.Prueba, Ruta: a.Ruta, Href: links.File(a.Ruta)}
		switch a.Clase {
		case debilitadas.Borrada:
			// Ya no está en @tx: se enlaza el cambio, que la enseña quitada.
			d.Que, d.Href = textos.DebilBorrada.T(ctx), ref.Base()+"/cambio/"+strconv.FormatUint(tx, 10)+"/archivos"
		case debilitadas.Saltada:
			d.Que = textos.DebilSaltada.T(ctx)
		case debilitadas.Menos:
			d.Que = textos.DebilMenos.T(ctx, a.Antes, a.Despues)
		case debilitadas.Casos:
			d.Que = textos.DebilCasos.T(ctx, a.Antes, a.Despues)
		case debilitadas.Sola:
			d.Que = textos.DebilSola.T(ctx)
		default:
			continue
		}
		if a.Linea > 0 {
			d.Href += "#L" + strconv.Itoa(a.Linea)
		}
		out = append(out, d)
	}
	return out
}

// pedidoDebiles junta en el pedido lo que debilitan sus cambios de este proyecto que siguen puestos.
func (s *Server) pedidoDebiles(ctx context.Context, ref vbase.ProjectRef, own []issues.PedidoChange, vm *vrevision.PedidoVM) {
	ctx, cancel := context.WithTimeout(ctx, debilesPlazo)
	defer cancel()
	for _, c := range own {
		if c.RevertedBy != 0 || ctx.Err() != nil {
			continue
		}
		got := s.debiles(ctx, ref, c.Tx, nil)
		vm.PruebasNuevas += got.Nuevas
		for _, d := range debilesVM(ctx, ref, c.Tx, got.Avisos) {
			d.Cambio = "@" + strconv.FormatUint(c.Tx, 10)
			vm.Debiles = append(vm.Debiles, d)
		}
	}
}
