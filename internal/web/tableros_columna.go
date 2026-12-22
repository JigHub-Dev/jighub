package web

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

// Columnas del tablero de tarjetas (docs/TABLEROS.md, «Columnas»): «Añadir aquí» y el límite por columna.

// BoardNew es lo que la isla necesita para «Añadir aquí»: a dónde enviar, a dónde volver y en qué proyectos puede abrir
// issues quien mira.
type BoardNew struct {
	Action   string   `json:"accion"`
	Back     string   `json:"volver"`
	Projects []string `json:"proyectos,omitempty"`
}

// boardColumns pone en las columnas su límite y, si quien mira puede añadir, el formulario. Lo que se cuenta sale de d.Items,
// que solo trae lo que puede leer: el aviso no dice nada de proyectos ajenos.
func boardColumns(data *BoardData, c *boardCtx, d *boards.Data, f *boards.Field, items []boards.Item, projects []store.Project, back string) {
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
	data.New = &BoardNew{Action: c.base() + "/columna", Back: back}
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

// columnAdd crea desde una columna un borrador o, con «proyecto», un issue. El issue pasa por lo mismo que al abrirlo a mano:
// permiso, bloqueos y límites de interacción (mayWrite), proyecto archivado, plantilla obligatoria, topes de texto y avisos.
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
	var target *store.Project
	for _, p := range s.readableProjects(r.Context(), c) {
		if p.Slug == slug {
			p := p
			target = &p
		}
	}
	if target == nil {
		s.boardFail(w, r, c, errString("Elige un proyecto donde puedas abrir issues."), http.StatusUnprocessableEntity)
		return
	}
	switch {
	case target.ArchivedAt.Valid:
		s.boardFail(w, r, c, errString("Ese proyecto está archivado: es de solo lectura."), http.StatusForbidden)
		return
	case target.JigdDoubtMs != nil:
		s.boardFail(w, r, c, errString("En jig ese proyecto se volvió a crear con el mismo nombre: hay que decidir en la web cuál es."), http.StatusConflict)
		return
	}
	ref := ProjectRef{Org: c.Org, Project: *target}
	r, ok := s.mayWrite(w, r, ref, c.User, authz.ProjectComment)
	if !ok {
		return
	}
	if !s.catalogFor(r.Context(), ref).BlankEnabled {
		s.boardFail(w, r, c, errString(target.Slug+" pide usar una plantilla para abrir issues: ábrelo desde el proyecto."), http.StatusUnprocessableEntity)
		return
	}
	iss, err := s.boards.svc.OpenIssueIn(r.Context(), c.Board, col, convProject(ref), title, c.conv())
	if err == nil {
		s.pulseWrite(r, ref)
	}
	s.boardDone(w, r, c, err, "Abrí "+target.Slug+"#"+strconv.Itoa(iss.Number)+" en la columna.")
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
