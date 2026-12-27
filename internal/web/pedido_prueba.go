package web

// La prueba de un pedido en su página (issues.Proof). Quien llama ya comprobó que se puede ver el pedido; lo que llega de
// issues ya viene tapado para quien no es miembro.

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/md"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// pedidoProof devuelve la prueba lista para pintar (nil si no se pudo leer: no se dice «sin prueba» sin saberlo) y dice qué
// archivos dejados no van debajo: las capturas que ya enseña y las de las pruebas que reemplazó. Uno de estas que se volvió a
// dejar después (una versión más nueva) sí va.
func (s *Server) pedidoProof(ctx context.Context, p conv.Project, read func(context.Context) (issues.Proof, error)) (*vrevision.PedidoPrueba, func(issues.LeftFile) bool) {
	got, err := read(ctx)
	if err != nil {
		slog.WarnContext(ctx, "pedido: prueba sin leer", "proyecto", p.Slug, "error", err)
		return nil, func(issues.LeftFile) bool { return false }
	}
	v, shown := s.pruebaVista(ctx, p, got)
	return v, func(f issues.LeftFile) bool { return shown[f.ID] || f.Rev <= got.Earlier[f.ID] }
}

// pruebaVista prepara para pintar una prueba ya leída; la comparten el pedido y la página de un cambio (prueba_del_cambio.go).
func (s *Server) pruebaVista(ctx context.Context, p conv.Project, got issues.Proof) (*vrevision.PedidoPrueba, map[uuid.UUID]bool) {
	v := &vrevision.PedidoPrueba{Estado: got.State}
	if got.State == issues.ProofNone {
		return v, nil
	}
	v.Por, v.Agente, v.Cuando = got.By, got.Agent, got.At
	if html, err := md.Render(ctx, []byte(got.What)); err != nil && html == "" {
		slog.WarnContext(ctx, "pedido: texto de la prueba", "proyecto", p.Slug, "error", err)
		v.Que = templ.Raw("<p>" + templ.EscapeString(got.What) + "</p>")
	} else {
		v.Que = templ.Raw(html)
	}
	if u, err := url.Parse(got.TryURL); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil {
		v.Enlace, v.Dominio = got.TryURL, u.Host
	}
	shown := map[uuid.UUID]bool{}
	image := func(f *issues.ProofFile) *vrevision.PedidoImagen {
		if f == nil {
			return nil
		}
		shown[f.ID] = true
		if f.Gone {
			return &vrevision.PedidoImagen{}
		}
		return &vrevision.PedidoImagen{URL: p.Base() + "/pedido-archivo/" + f.ID.String() + "?rev=" + strconv.Itoa(f.Rev)}
	}
	for _, shot := range got.Shots {
		v.Capturas = append(v.Capturas, vrevision.PedidoCaptura{Pie: shot.Caption, Antes: image(shot.Before), Despues: image(shot.After), Iguales: shot.Same})
	}
	txs := func(list []uint64) []vrevision.PedidoTx {
		out := make([]vrevision.PedidoTx, 0, len(list))
		for _, n := range list {
			out = append(out, vrevision.PedidoTx{N: n, Href: vbase.TxHref(p.Base(), n)})
		}
		return out
	}
	v.Cubre, v.Faltan, v.Deshechos = txs(got.Changes), txs(got.Missing), txs(got.Reverted)
	return v, shown
}
