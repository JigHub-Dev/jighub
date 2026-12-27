package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/textos"
	"strconv"
)

// PeopleVM es la pantalla «Quién contribuye».
type PeopleVM struct {
	Page Page
	Ref  ProjectRef
	Days int // 0: desde siempre
	Data community.Contributors
	// La ayuda anotada a mano (reconocidas.go): a quien mantiene, el formulario y la lista; a cada cual, lo suyo.
	Maintains bool
	Noted     []community.CreditRow
	Mine      []community.CreditRow
}

var peopleRanges = []int{30, 90, 365, 0}

func peopleRangeLabel(ctx context.Context, days int) string {
	switch days {
	case 0:
		return textos.ComunidadGenteDesdeSiempre.T(ctx)
	case 365:
		return textos.ComunidadGenteUnAno.T(ctx)
	}
	return textos.ComunidadGenteDias.T(ctx, days)
}

// unnamedText dice cuántas cuentas ayudaron sin publicar su perfil.
func unnamedText(ctx context.Context, n int) string {
	if n == 1 {
		return textos.ComunidadGenteSinPerfilUna.T(ctx)
	}
	return textos.ComunidadGenteSinPerfilVarias.T(ctx, strconv.Itoa(n))
}
