package vbase

import (
	"jighub/internal/community"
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

func peopleRangeLabel(days int) string {
	switch days {
	case 0:
		return "Desde siempre"
	case 365:
		return "Un año"
	}
	return strconv.Itoa(days) + " días"
}

// unnamedText dice cuántas cuentas ayudaron sin publicar su perfil.
func unnamedText(n int) string {
	if n == 1 {
		return "Además ayudó una cuenta que no publica su perfil."
	}
	return "Además ayudaron " + strconv.Itoa(n) + " cuentas que no publican su perfil."
}
