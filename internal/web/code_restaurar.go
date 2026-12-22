package web

import (
	"net/http"
	"path"
	"strconv"
	"unicode/utf8"

	"jighub/internal/store"
)

// Restaurar un archivo como estaba en un @N (docs/diseno/RESTAURAR-Y-COMPARAR.md). Esta página no escribe nada: es el editor
// de siempre con la versión vieja ya puesta sobre lo que hay en la punta. Guardar pasa por el mismo camino que cualquier
// edición (land o propuesta, zonas, choques, topes y auditoría).

// restoreOpen atiende `GET /{org}/{proj}/restaurar/ruta?de=@N`.
func (s *Server) restoreOpen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	ctx := r.Context()
	rel, err := checkEditPath(r.PathValue("path"))
	if err != nil {
		s.fail(w, r, http.StatusNotFound, "Esa ruta no es válida", err.Error())
		return
	}
	n, ok := parseJump(r.URL.Query().Get("de"))
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "Ese @N no vale", "Usa un número de cambio, por ejemplo ?de=@35.")
		return
	}
	// Cada apertura lee dos versiones y las compara: cuenta como una comparación del editor.
	if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, "Demasiadas comparaciones seguidas", overRate(w, r, view, u.ID.String(), editViews))
		return
	}
	tip, err := s.editTip(ctx, ref.Project)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	at := "@" + strconv.FormatUint(n, 10)
	if n > tip {
		s.fail(w, r, http.StatusNotFound, "Ese cambio todavía no existe", "El tronco va en @"+strconv.FormatUint(tip, 10)+".")
		return
	}
	old, err := s.editSnapshot(ctx, ref.Project.JigdProject, n, rel)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	switch {
	case !old.Exists:
		s.fail(w, r, http.StatusNotFound, "Ese archivo no existe en "+at, "Pudo crearse después o borrarse antes. Mira su historia para saber en qué @N estuvo.")
		return
	case old.Kind != "file":
		s.fail(w, r, http.StatusUnprocessableEntity, "Esa ruta no era un archivo en "+at, "Desde la web solo se restaura un archivo de texto cada vez.")
		return
	case !old.Text():
		why := msgEditTooBig
		if !old.TooBig {
			why = editableText(old.Content)
		}
		s.fail(w, r, http.StatusUnprocessableEntity, "Esa versión no se puede restaurar desde la web", why)
		return
	}
	cur, err := s.editSnapshot(ctx, ref.Project.JigdProject, tip, rel)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if cur.Exists && !cur.Text() {
		s.fail(w, r, http.StatusUnprocessableEntity, "No se puede reemplazar lo que hay ahora",
			"En la punta esa ruta es una carpeta, un enlace, un binario o un archivo de más de 1 MiB: el editor web no la reescribe.")
		return
	}
	now, then := toLF(string(cur.Content)), toLF(string(old.Content))
	if cur.Exists && now == then {
		s.fail(w, r, http.StatusConflict, "Ya está como en "+at, "El texto del archivo en la punta es el mismo: no hay nada que restaurar.")
		return
	}
	crumbsOf := rel
	if !cur.Exists {
		crumbsOf = "" // las migas enlazarían a un archivo que hoy no existe
	}
	vm, err := s.editPage(ctx, ref, u, crumbsOf, "Restaurar")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Title = "Restaurar " + path.Base(rel) + " · " + ref.Project.Name
	vm.Mode, vm.Tab, vm.Restores = "crear", "cambios", n
	vm.Base, vm.Path = tip, rel
	if cur.Exists {
		vm.Mode, vm.Orig, vm.Hash = "editar", rel, cur.Stamp
	}
	vm.Exec = old.Exec
	vm.EOL, vm.Mixed = eolOf(old.Content)
	vm.Content = then
	vm.Motive = restoreMotive(rel, at)
	vm.CancelHref = ref.Base() + "/historia/" + escPath(rel)
	vm.Diff, vm.Added, vm.Removed, vm.Hidden = diffOf(ctx, now, then)
	vm.Zone, vm.ZoneUnsure = s.editZone(ctx, ref.Project, rel)
	s.render(w, r, http.StatusOK, editorPage(vm))
}

// restoreMotive es el motivo que se propone, siempre dentro de lo que admite el formulario.
func restoreMotive(rel, at string) string {
	for _, name := range []string{rel, path.Base(rel)} {
		if m := "Restaurar " + name + " como estaba en " + at; utf8.RuneCountInString(m) <= maxEditMotive {
			return m
		}
	}
	return "Restaurar un archivo como estaba en " + at
}

// restoreHref es la dirección que abre la restauración de rel como estaba en @tx.
func restoreHref(base, rel string, tx uint64) string {
	return base + "/restaurar/" + escPath(rel) + "?de=" + strconv.FormatUint(tx, 10)
}
