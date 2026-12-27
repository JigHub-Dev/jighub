package vbase

import (
	"context"
	"jighub/internal/authz"
	"jighub/internal/textos"
	"strings"
)

// CustomPermOpt es una casilla de permiso.
type CustomPermOpt struct {
	Action, Label string
	Checked       bool
}

// CustomRoleRow es un rol propio en una pantalla.
type CustomRoleRow struct {
	ID, Name string
	Base     authz.Role
	Perms    []CustomPermOpt
	Holders  int
}

// Summary dice en una línea qué es el rol.
func (r CustomRoleRow) Summary(ctx context.Context) string {
	var on []string
	for _, p := range r.Perms {
		if p.Checked {
			on = append(on, p.Label)
		}
	}
	return textos.OrgERolResumen.T(ctx, r.Base.LabelIn(ctx), strings.Join(on, "; "))
}
