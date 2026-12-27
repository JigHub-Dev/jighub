package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"strconv"
)

func LinkNums() []int {
	out := make([]int, community.MaxProfileLinks)
	for i := range out {
		out[i] = i
	}
	return out
}

func LinkID(kind string, i int) string { return "enlace-" + kind + "-" + strconv.Itoa(i+1) }

func LinkLabelText(i int) string {
	return LinkLabelTextIn(idioma.ConPeticion(context.Background(), idioma.ES), i)
}

func LinkLabelTextIn(ctx context.Context, i int) string {
	return textos.ComunidadGenteEnlaceEtiqueta.T(ctx, i+1)
}

func LinkURLText(i int) string {
	return LinkURLTextIn(idioma.ConPeticion(context.Background(), idioma.ES), i)
}

func LinkURLTextIn(ctx context.Context, i int) string {
	return textos.ComunidadGenteEnlaceDireccion.T(ctx, i+1)
}
