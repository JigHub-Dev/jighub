package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// Columnas del tablero de tarjetas (docs/TABLEROS.md, «Columnas»): «Añadir aquí» y el límite por columna.

// boardColumns pone en las columnas su límite y, si quien mira puede añadir, el formulario. Lo que se cuenta sale de d.Items,
// que solo trae lo que puede leer: el aviso no dice nada de proyectos ajenos.
func boardColumns(data *vtrabajo.BoardData, c *boardCtx, d *boards.Data, f *boards.Field, items []boards.Item, projects []store.Project, back string) {
	if f == nil {
		return
	}
	limits := map[string]int{}
	for _, o := range f.Options {
		limits[o.ID.String()] = o.Limit
	}
	for _, it := range f.Iterations {
		limits[it.ID.String()] = it.Limit
	}
	all, shown := columnCounts(*f, d.Items), columnCounts(*f, items)
	for i := range data.Cols {
		id := data.Cols[i].ID
		if n := limits[id]; n > 0 {
			data.Cols[i].Max, data.Cols[i].Out = n, all[id]-shown[id]
		}
	}
	if !c.Edit || c.Board.Closed() {
		return
	}
	data.New = &vtrabajo.BoardNew{Action: c.base() + "/columna", Back: back}
	for _, p := range projects {
		if !p.ArchivedAt.Valid && p.JigdDoubtMs == nil && !secciones.Off(p, secciones.Issues) {
			data.New.Projects = append(data.New.Projects, p.Slug)
		}
	}
}

// columnCounts cuenta los ítems de cada columna del campo; "" es «sin valor».
func columnCounts(f boards.Field, items []boards.Item) map[string]int {
	out := map[string]int{}
	for _, it := range items {
		col := ""
		if v, ok := it.Values[f.ID]; ok {
			if f.Kind == boards.KindSelect {
				col = v.OptionID.String()
			} else {
				col = v.IterationID.String()
			}
		}
		out[col]++
	}
	return out
}

// boardTarget resuelve el proyecto en el que un tablero va a abrir un issue y pide lo mismo que abrirlo a mano: permiso,
// bloqueos y límites de interacción (mayWrite), proyecto archivado o en duda y plantilla obligatoria. Si no se puede, ya
// respondió.
func (s *Server) boardTarget(w http.ResponseWriter, r *http.Request, c *boardCtx, slug string) (vbase.ProjectRef, *http.Request, bool) {
	var ref vbase.ProjectRef
	ps, err := s.boardProjects(r.Context(), c)
	if err != nil {
		s.boardFail(w, r, c, err, http.StatusInternalServerError)
		return ref, r, false
	}
	i := slices.IndexFunc(ps, func(p store.Project) bool { return p.Slug == slug })
	if i < 0 {
		s.boardFail(w, r, c, errString("Elige un proyecto donde puedas abrir issues."), http.StatusUnprocessableEntity)
		return ref, r, false
	}
	switch {
	case ps[i].ArchivedAt.Valid:
		s.boardFail(w, r, c, errString("Ese proyecto está archivado: es de solo lectura."), http.StatusForbidden)
		return ref, r, false
	case ps[i].JigdDoubtMs != nil:
		s.boardFail(w, r, c, errString("En jig ese proyecto se volvió a crear con el mismo nombre: hay que decidir en la web cuál es."), http.StatusConflict)
		return ref, r, false
	}
	ref = vbase.ProjectRef{Org: c.Org, Project: ps[i]}
	r, ok := s.mayWrite(w, r, ref, c.User, authz.ProjectComment)
	if !ok {
		return ref, r, false
	}
	if !s.catalogFor(r.Context(), ref, c.User).BlankEnabled {
		s.boardFail(w, r, c, errString(ps[i].Slug+" pide usar una plantilla para abrir issues: ábrelo desde el proyecto."), http.StatusUnprocessableEntity)
		return ref, r, false
	}
	return ref, r, true
}

// columnAdd crea desde una columna un borrador o, con «proyecto», un issue (boardTarget, topes de texto y avisos).
func (s *Server) columnAdd(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	_ = r.ParseForm()
	field, err := uuid.Parse(r.PostFormValue("campo"))
	if err != nil {
		s.boardFail(w, r, c, boards.ErrField, http.StatusUnprocessableEntity)
		return
	}
	col := boards.Column{FieldID: field, Value: r.PostFormValue("columna")}
	title, slug := r.PostFormValue("titulo"), r.PostFormValue("proyecto")
	if slug == "" {
		_, err := s.boards.svc.AddDraftIn(r.Context(), c.Board, col, title, c.conv())
		s.boardDone(w, r, c, err, "Borrador añadido a la columna.")
		return
	}
	ref, r, ok := s.boardTarget(w, r, c, slug)
	if !ok {
		return
	}
	iss, err := s.boards.svc.OpenIssueIn(r.Context(), c.Board, col, convProject(ref), title, c.conv())
	if err == nil {
		s.pulseWrite(r, ref)
	}
	s.boardDone(w, r, c, err, "Abrí "+ref.Project.Slug+"#"+strconv.Itoa(iss.Number)+" en la columna.")
}

// columnLimits guarda los límites de las columnas de un campo: limite_<id de opción o iteración>; vacío o 0, sin límite.
func (s *Server) columnLimits(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	field, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	_ = r.ParseForm()
	limits := map[uuid.UUID]int{}
	for k := range r.PostForm {
		rest, found := strings.CutPrefix(k, "limite_")
		if !found {
			continue
		}
		id, err := uuid.Parse(rest)
		if err != nil {
			s.boardFail(w, r, c, boards.ErrOption, http.StatusUnprocessableEntity)
			return
		}
		n := 0
		if v := strings.TrimSpace(r.PostFormValue(k)); v != "" {
			if n, err = strconv.Atoi(v); err != nil {
				s.boardFail(w, r, c, boards.ErrLimit, http.StatusUnprocessableEntity)
				return
			}
		}
		limits[id] = n
	}
	s.boardDone(w, r, c, s.boards.svc.SetLimits(r.Context(), c.Board, field, limits), "Límites guardados.")
}
