package web

import (
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Convertir una casilla de la descripción de un issue en sub-issue (docs/diseno/CASILLA-A-SUB-ISSUE.md). El botón lo pinta
// internal/md junto a cada casilla sin marcar.

func init() {
	for k, v := range map[string][2]string{
		"casilla-sub": {"ok", "Sub-issue abierto y enlazado a la casilla."},
		"casilla-no":  {"aviso", "Esa casilla no se puede convertir: tiene que estar sin marcar, con texto y sin un #número delante."},
	} {
		flashTexts[k] = v
	}
}

// issueTaskConvert: POST issues/{n}/casilla. Campos: n (el número de la casilla) y rev (la revisión de la descripción que se
// estaba viendo). Pide poder reescribir la descripción y poder abrir un issue.
func (s *Server) issueTaskConvert(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	perms := s.issuePerms(ctx, &u, ref)
	if !isAuthor(i, &u) && !perms.Triage {
		s.deny(w, r, ref)
		return
	}
	rights, err := s.issueRights(ctx, ref, u, i)
	if err == nil {
		err = rights.Rewrite
	}
	if err != nil {
		s.issueBack(w, r, ref, i, err, "", "descripcion")
		return
	}
	// Como al abrir a mano: si el proyecto pide plantilla, sin triaje no se abre uno en blanco.
	if !perms.Triage && !s.catalogFor(ctx, ref, &u).BlankEnabled {
		s.issueBack(w, r, ref, i, nil, "issue-sin-plantilla", "descripcion")
		return
	}
	n, _ := strconv.Atoi(r.FormValue("n"))
	rev, _ := strconv.Atoi(r.FormValue("rev"))
	child, err := s.issues.ConvertTask(ctx, convProject(ref), i.Number, convActor(u), n, rev, perms.Triage)
	code := "casilla-sub"
	switch {
	case err != nil && child.Number != 0: // el sub-issue quedó abierto y enlazado: solo faltó anotarlo en la línea de tiempo
		s.logErr(r, err)
		err = nil
	case errors.Is(err, conv.ErrStale), errors.Is(err, conv.ErrBadTask):
		code, err = "tarea-vieja", nil
	case errors.Is(err, conv.ErrTaskFixed):
		code, err = "casilla-no", nil
	}
	s.issueBack(w, r, ref, i, err, code, "descripcion")
}
