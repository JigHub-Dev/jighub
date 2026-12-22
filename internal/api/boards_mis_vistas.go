package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
)

// Las vistas propias de cada persona (docs/diseno/VISTAS-DE-TABLERO-POR-PERSONA.md). Piden lo que la web: leer el tablero
// siendo quien se es (boards.Access.CanKeepViews), no poder cambiarlo ni que esté abierto. Además, el token lleva `org.read`.
// internal/boards filtra cada consulta por su dueña: la de otra persona no existe.

func viewView(v boards.View, def uuid.UUID) viewJSON {
	c := v.Config
	return viewJSON{ID: v.ID.String(), Name: v.Name, Layout: v.Layout, Filter: c.Filter, Sort: c.Sort, Desc: c.Desc, Group: c.Group,
		Columns: c.Columns, Field: c.Field, Dates: c.Dates, Start: c.Start, Scale: c.Scale, Mine: v.Personal, Default: v.ID == def}
}

// boardKeeper resuelve el tablero de la ruta para escribir algo propio.
func (a *boardAPI) boardKeeper(w http.ResponseWriter, r *http.Request, c caller) (boards.Board, bool) {
	org, b, good := a.boardOf(w, r, c)
	if !good {
		return b, false
	}
	// Un tablero público se lee sin mirar el alcance del token; escribir, aunque sea algo propio, sí lo mira.
	if !c.actor.Token.AllowsOrg(authz.OrgRead, org.ID) || !a.Access.CanKeepViews(r.Context(), c.actor, b) {
		a.deny(w, r, c, authz.OrgRead, "board", b.ID.String())
		return b, false
	}
	return b, true
}

// myViewID lee el {id} de la ruta; uno que no es un id responde como una vista que no existe.
func (a *boardAPI) myViewID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failBoard(w, boards.ErrView)
		return uuid.Nil, false
	}
	return id, true
}

func (a *boardAPI) boardMyViewCreate(w http.ResponseWriter, r *http.Request, c caller) {
	b, good := a.boardKeeper(w, r, c)
	if !good {
		return
	}
	var in boardMyViewIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	v, err := a.Boards.AddMyView(r.Context(), b, c.actor.ID, in.Name, in.Layout, boards.ViewConfig{
		Filter: strings.TrimSpace(in.Filter), Sort: in.Sort, Desc: in.Desc, Group: in.Group, Columns: in.Columns,
		Field: in.Field, Dates: in.Dates, Start: in.Start, Scale: in.Scale,
	})
	if err != nil {
		a.failBoard(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(viewView(v, uuid.Nil))
}

func (a *boardAPI) boardMyViewPatch(w http.ResponseWriter, r *http.Request, c caller) {
	b, good := a.boardKeeper(w, r, c)
	if !good {
		return
	}
	id, good := a.myViewID(w, r)
	if !good {
		return
	}
	var in boardMyViewPatch
	if !a.decodeBody(w, r, &in) {
		return
	}
	v, err := a.Boards.ChangeMyView(r.Context(), b, c.actor.ID, id, boards.MyViewChange{
		Name: in.Name, Filter: in.Filter, Sort: in.Sort, Desc: in.Desc, Group: in.Group, Columns: in.Columns,
		Field: in.Field, Dates: in.Dates, Start: in.Start, Scale: in.Scale,
	})
	if err != nil {
		a.failBoard(w, err)
		return
	}
	// La respuesta dice si es la elegida, como el GET del tablero.
	d := &boards.Data{Board: b}
	if err := a.Boards.WithMine(r.Context(), d, c.actor.ID); err != nil {
		a.failBoard(w, err)
		return
	}
	ok(w, viewView(v, d.Default))
}

func (a *boardAPI) boardMyViewDelete(w http.ResponseWriter, r *http.Request, c caller) {
	b, good := a.boardKeeper(w, r, c)
	if !good {
		return
	}
	id, good := a.myViewID(w, r)
	if !good {
		return
	}
	if err := a.Boards.DeleteMyView(r.Context(), b, c.actor.ID, id); err != nil {
		a.failBoard(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *boardAPI) boardDefaultView(w http.ResponseWriter, r *http.Request, c caller) {
	b, good := a.boardKeeper(w, r, c)
	if !good {
		return
	}
	var in boardDefaultViewIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	var id uuid.UUID
	if in.View != "" {
		parsed, err := uuid.Parse(in.View)
		if err != nil {
			a.failBoard(w, boards.ErrView)
			return
		}
		id = parsed
	}
	if err := a.Boards.SetDefaultView(r.Context(), b, c.actor.ID, id); err != nil {
		a.failBoard(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
