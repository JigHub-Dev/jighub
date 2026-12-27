package vbase

import (
	"context"
	"strconv"

	"jighub/internal/geojson"
	"jighub/internal/textos"
)

// geoName es cómo se llama un elemento en la lista y en el dibujo.
func geoName(ctx context.Context, i int, e geojson.Element) string {
	if e.Name != "" {
		return e.Name
	}
	return textos.CodigoVerElementoN.T(ctx, i+1)
}

// geoExtent dice qué trozo del mundo abarca lo dibujado.
func geoExtent(ctx context.Context, m *geojson.Map) string {
	return textos.CodigoVerLongitud.T(ctx, degrees(m.West), degrees(m.East)) + ", " + textos.CodigoVerLatitud.T(ctx, degrees(m.South), degrees(m.North))
}

func degrees(v float64) string { return strconv.FormatFloat(v, 'f', 4, 64) + "°" }

// geoNotices es lo que se recortó o descartó, para decirlo.
func geoNotices(ctx context.Context, m *geojson.Map) []string {
	var out []string
	if m.Cut > 0 {
		out = append(out, textos.CodigoVerSinDibujar.T(ctx, PluralIn(ctx, m.Cut, textos.CodigoVerElementoQuedo, textos.CodigoVerElementosQuedaron),
			ThousandsIn(ctx, geojson.MaxElements), ThousandsIn(ctx, geojson.MaxVertices)))
	}
	if m.Discarded > 0 {
		out = append(out, textos.CodigoVerDescartadas.T(ctx, PluralIn(ctx, m.Discarded, textos.CodigoVerPosicionDescartada, textos.CodigoVerPosicionesDescartas)))
	}
	if m.Empty > 0 {
		out = append(out, textos.CodigoVerSinGeometria.T(ctx, PluralIn(ctx, m.Empty, textos.CodigoVerElementoSinGeom, textos.CodigoVerElementosSinGeom)))
	}
	if m.Deep {
		out = append(out, textos.CodigoVerAnidadas.T(ctx, geojson.MaxDepth))
	}
	if m.PropsCut {
		out = append(out, textos.CodigoVerPropsCortadas.T(ctx))
	}
	return out
}
