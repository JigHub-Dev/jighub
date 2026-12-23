package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
)

// Las vistas propias de cada cuenta, persona o agente (docs/diseno/VISTAS-DE-TABLERO-POR-PERSONA.md). Piden lo que la web: leer el tablero
// siendo quien se es (boards.Access.CanKeepViews), no poder cambiarlo ni que esté abierto. Además, el token lleva `org.read`.
// internal/boards filtra cada consulta por su dueña: la de otra cuenta no existe.

func viewView(v boards.View, def uuid.UUID) viewJSON {
	c := v.Config
	var columns []string
	for _, k := range c.Columns {
		columns = append(columns, boards.ColumnName(k))
	}
	return viewJSON{ID: v.ID.String(), Name: v.Name, Layout: v.Layout, Filter: c.Filter, Sort: boards.ColumnName(c.Sort), Desc: c.Desc, Group: boards.ColumnName(c.Group),
		Columns: columns, Field: c.Field, Dates: c.Dates, Start: c.Start, Scale: c.Scale, Mine: v.Personal, Default: v.ID == def}
}

// viewKeys pasa a lo que se guarda el `sort`, `group` y `columns` que traiga una vista (lo que va en nil no se toca); con
// falso ya contestó. prev es lo que la vista ya tenía: devolverlo tal cual vale aunque hoy no se reconozca (un campo borrado).
func (a *boardAPI) viewKeys(w http.ResponseWriter, r *http.Request, b boards.Board, prev boards.ViewConfig, sort, group *string, columns *[]string) bool {
	fields, err := a.Boards.Fields(r.Context(), b)
	if err != nil {
		a.failBoard(w, err)
		return false
	}
	for _, x := range []struct {
		field string
		value *string
		prev  string
		key   func([]boards.Field, string) (string, bool)
		names func([]boards.Field) []string
	}{{"sort", sort, prev.Sort, boards.SortKey, boards.SortNames}, {"group", group, prev.Group, boards.GroupKey, boards.GroupNames}} {
		if x.value == nil || *x.value == "" {
			continue
		}
		if key, found := x.key(fields, *x.value); found {
			*x.value = key
		} else if *x.value == boards.ColumnName(x.prev) {
			*x.value = x.prev
		} else {
			failChoice(w, http.StatusUnprocessableEntity, "invalid", x.field, x.names(fields))
			return false
		}
	}
	if columns != nil {
		// Las columnas que no se reconocen se guardan como van: la tabla no las enseña.
		for i, c := range *columns {
			if key, found := boards.SortKey(fields, c); found {
				(*columns)[i] = key
			}
		}
	}
	return true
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
	if !a.decodeBody(w, r, &in) || !a.viewKeys(w, r, b, boards.ViewConfig{}, &in.Sort, &in.Group, &in.Columns) {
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
	out := viewView(v, uuid.Nil)
	out.URL = a.boardPageURL(r, b) + "?v=" + out.ID
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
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
	mine, err := a.Boards.MyViews(r.Context(), b, c.actor.ID)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	i := slices.IndexFunc(mine, func(v boards.View) bool { return v.ID == id })
	if i < 0 {
		a.failBoard(w, boards.ErrView)
		return
	}
	if !a.viewKeys(w, r, b, mine[i].Config, in.Sort, in.Group, in.Columns) {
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
