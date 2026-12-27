package web

// El diseño propio por la API (internal/api/diseno.go): los mismos pasos que los botones del editor, sobre el mismo destino.
// Quien llama ya comprobó el permiso.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"jighub/internal/api"
	"jighub/internal/diseno"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

type designAPI struct{ s *Server }

func (d designAPI) target(ctx context.Context, u store.User, org *store.Organization) designTarget {
	if org == nil {
		return d.s.profileDesignTarget(ctx, u)
	}
	return d.s.orgDesignTarget(ctx, u, *org)
}

func (d designAPI) Design(ctx context.Context, u store.User, org *store.Organization) (api.DesignState, error) {
	var draft, pub *vbase.SavedDesign
	var undo bool
	var err error
	if org == nil {
		draft, pub, undo, _, err = d.s.profileDesign(ctx, u)
	} else {
		draft, pub, undo, _, err = d.s.orgDesign(ctx, *org)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return api.DesignState{}, err
	}
	held, err := d.target(ctx, u, org).held()
	if err != nil {
		return api.DesignState{}, err
	}
	return api.DesignState{Draft: draft != nil, Published: pub != nil, CanUndo: undo, Withdrawn: held}, nil
}

// said devuelve como DesignError lo que se le puede contar a quien llama.
func (d designAPI) said(ctx context.Context, err error) error {
	if msg := designNote(ctx, err, ""); msg != "" {
		return &api.DesignError{Msg: msg}
	}
	return err
}

func (d designAPI) ChangeDesign(ctx context.Context, u store.User, org *store.Organization, action string) (api.DesignState, error) {
	ctx = idioma.Con(ctx, string(idioma.ES)) // la API habla español
	t := d.target(ctx, u, org)
	var warnings []string
	switch action {
	case "undo":
		if err := t.undo(); err != nil {
			return api.DesignState{}, d.said(ctx, err)
		}
	case "unpublish":
		if err := t.unpublish(); err != nil {
			return api.DesignState{}, d.said(ctx, err)
		}
	case "import", "publish":
		design := t.start
		draft, err := t.draft()
		if err != nil {
			return api.DesignState{}, err
		}
		if draft != nil {
			design = *draft
		}
		if action == "import" {
			h, c, err := t.files()
			if err != nil {
				return api.DesignState{}, &api.DesignError{Msg: err.Error()}
			}
			design.Mode, design.HTML, design.CSS = "codigo", h, c
		}
		if len(design.HTML)+len(design.CSS) > diseno.MaxSource {
			return api.DesignState{}, &api.DesignError{Msg: diseno.ErrTooBig.Error()}
		}
		raw, err := json.Marshal(design)
		if err != nil {
			return api.DesignState{}, err
		}
		// Primero las imágenes: si el diseño no se puede pintar, no se guarda.
		if warnings, err = t.fetch(design); err != nil {
			return api.DesignState{}, d.said(ctx, err)
		}
		if err := t.save(raw); err != nil {
			return api.DesignState{}, d.said(ctx, err)
		}
		if action == "publish" {
			if err := t.publish(design); err != nil {
				return api.DesignState{}, d.said(ctx, err)
			}
		}
		if err := t.prune(); err != nil {
			slog.ErrorContext(ctx, "no se pudieron borrar imágenes sin uso", "error", err)
		}
	default:
		return api.DesignState{}, &api.DesignError{Msg: "`action` es import, publish, unpublish o undo." /* idioma: no */}
	}
	state, err := d.Design(ctx, u, org)
	state.Warnings = warnings
	return state, err
}
