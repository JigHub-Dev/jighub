package api

// Un «no existe» de etiqueta, hito, tipo de issue o campo de tablero dice además cuáles hay: sin eso, quien planifica por
// API, MCP o `jh` tiene que adivinar y volver a intentar.

import (
	"context"
	"fmt"
	"strings"

	"jighub/internal/boards"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// valuesShown es cuántos valores caben en un mensaje de error.
const valuesShown = 30

// withValues añade a err lo que se pidió y lo que hay, en el texto y en `error.details.allowed`. errors.Is sigue viendo err.
func withValues(err error, asked string, have []string, none string) error {
	d, known := fieldOf(err)
	if len(have) == 0 {
		err = fmt.Errorf("%w («%s»). %s", err, asked, none)
	} else {
		more := ""
		if len(have) > valuesShown {
			have, more = have[:valuesShown], " y más"
		}
		err = fmt.Errorf("%w («%s»). Hay: «%s»%s", err, asked, strings.Join(have, "», «"), more)
	}
	if !known {
		return err
	}
	d.Allowed = have
	return campoerr.Con(err, d)
}

func (a *API) milestoneByTitle(ctx context.Context, cp conv.Project, title string) (store.Milestone, error) {
	m, err := a.iss.Issues.MilestoneByTitle(ctx, cp, title)
	if err != issues.ErrMilestone {
		return m, err
	}
	all, lerr := a.iss.Issues.Milestones(ctx, cp)
	if lerr != nil {
		return m, err
	}
	var open []string
	for _, x := range all {
		if x.State == "open" {
			open = append(open, x.Title)
		}
	}
	return m, withValues(err, title, open, "No hay hitos abiertos: se crean en POST …/milestones (MCP save_milestone, jh hito crear).")
}

func (a *API) typeByName(ctx context.Context, cp conv.Project, name string) (issues.Type, error) {
	t, err := a.iss.Issues.TypeByName(ctx, cp.OrgID, name)
	if err != issues.ErrType {
		return t, err
	}
	all, lerr := a.iss.Issues.Types(ctx, cp.OrgID)
	if lerr != nil {
		return t, err
	}
	var names []string
	for _, x := range all {
		names = append(names, x.Name)
	}
	return t, withValues(err, name, names, "La organización no tiene tipos de issue.")
}

// valueChoices dice, ante una opción o iteración que no existe en f, cuáles tiene.
func valueChoices(err error, f boards.Field, raw string) error {
	var names []string
	switch {
	case err == boards.ErrOption:
		for _, o := range f.Options {
			names = append(names, o.Name)
		}
	case err == boards.ErrIteration && f.Kind == boards.KindIteration:
		for _, i := range f.Iterations {
			names = append(names, i.Title)
		}
	default:
		return err
	}
	return withValues(err, raw, names, "El campo no tiene ninguna todavía.")
}

// noField dice qué campos tiene el tablero cuando se nombra uno que no está.
func noField(d *boards.Data, ref string) error {
	var names []string
	for _, f := range d.Fields {
		names = append(names, f.Name)
	}
	return withValues(boards.ErrField, ref, names, "El tablero no tiene campos propios.")
}
