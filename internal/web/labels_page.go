package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Swatches son los colores que se ofrecen al crear una etiqueta (se puede escribir cualquier otro hexadecimal).
var Swatches = []string{"dc2626", "ea580c", "ca8a04", "16a34a", "0891b2", "2563eb", "7c3aed", "c026d3", "db2777", "6b7280"}

// nombresSwatch es cómo se dice cada uno: un código hexadecimal leído en voz alta no dice qué color es.
var nombresSwatch = map[string]string{
	"dc2626": "Rojo", "ea580c": "Naranja", "ca8a04": "Ámbar", "16a34a": "Verde", "0891b2": "Cian",
	"2563eb": "Azul", "7c3aed": "Violeta", "c026d3": "Fucsia", "db2777": "Rosa", "6b7280": "Gris",
}

// LabelsVM es el dato de la página de etiquetas del proyecto.
type LabelsVM struct {
	Page
	Labels      []labels.Label
	CanEdit     bool // mantenedor: renombrar, tapar heredadas, fusionar y añadir el juego
	CanAdd      bool // quien colabora: crear, color y descripción, y borrar a la papelera
	CanEditOrg  bool // dueño de la organización: el juego heredado
	Prefill     labels.Input
	PrefillOrg  bool // vuelve de un intento de crearla para toda la organización
	Swatches    []string
	OrgName     string
	ProjectOnly int
	Missing     []labels.Input // del juego de la organización que el proyecto no tiene (solo para quien gestiona etiquetas)
}

func (s *Server) labelsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "etiquetas", "Etiquetas", Crumb{Label: "Etiquetas"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	list, err := s.labels.Effective(ctx, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las etiquetas", err.Error())
		return
	}
	vm := LabelsVM{Page: pg, Labels: list, Swatches: Swatches, OrgName: ref.Org.Name,
		CanEdit:    s.can(ctx, u, authz.ProjectSettings, ref),
		CanAdd:     s.can(ctx, u, authz.ProjectSettings, ref) || s.can(ctx, u, authz.ProjectLand, ref),
		CanEditOrg: s.authz.Can(ctx, actorOf(u), authz.OrgSettings, authz.OrgRes(ref.Org.ID)),
		Prefill:    labels.Input{Name: strings.TrimSpace(r.URL.Query().Get("nombre")), Color: firstNonEmpty(r.URL.Query().Get("color"), Swatches[5]), Description: strings.TrimSpace(r.URL.Query().Get("descripcion"))},
		PrefillOrg: r.URL.Query().Get("organizacion") == "1",
	}
	s.avisoDobles(r, ref, &vm)
	for _, l := range list {
		if !l.Inherited {
			vm.ProjectOnly++
		}
	}
	if vm.CanEdit {
		set, err := s.orgLabelSet(ctx, ref)
		if err != nil { // la página sirve sin el botón
			s.logErr(r, err)
		}
		vm.Missing = labels.Missing(list, set)
	}
	s.render(w, r, http.StatusOK, labelsPageView(vm))
}

func labelInput(r *http.Request) labels.Input {
	color := r.FormValue("color")
	if c := strings.TrimSpace(r.FormValue("color_otro")); c != "" {
		color = c
	}
	return labels.Input{Name: r.FormValue("nombre"), Color: color, Description: r.FormValue("descripcion")}
}

// labelWriter deja escribir etiquetas a quien colabora o mantiene; lo que es solo de mantenedor lo mira cada acción.
func (s *Server) labelWriter(h writeFn) func(http.ResponseWriter, *http.Request, ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
		act := authz.ProjectLand
		if u != nil && s.can(r.Context(), u, authz.ProjectSettings, ref) {
			act = authz.ProjectSettings
		}
		s.writer(act, h)(w, r, ref, u)
	}
}

func (s *Server) labelCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	org := r.FormValue("organizacion") == "1"
	if org && !s.authz.Can(ctx, actorOf(&u), authz.OrgSettings, authz.OrgRes(ref.Org.ID)) {
		s.deny(w, r, ref)
		return
	}
	code, to := "etiq-ok", ref.Base()+"/etiquetas"
	in := labelInput(r)
	if !org && !s.can(ctx, &u, authz.ProjectSettings, ref) {
		list, err := s.labels.Effective(ctx, convProject(ref))
		if err != nil || labels.Shadows(list, in.Name) {
			s.deny(w, r, ref)
			return
		}
	}
	if _, err := s.labels.Create(ctx, convProject(ref), org, in); err != nil {
		code = flashFor(err)
		back := url.Values{"nombre": {in.Name}, "color": {in.Color}, "descripcion": {in.Description}} // lo escrito vuelve al formulario
		if org {
			back.Set("organizacion", "1")
		}
		to += "?" + back.Encode() + "#nueva"
	}
	s.setFlash(w, code)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// ownedLabel comprueba quién puede cambiar una etiqueta: las del proyecto, el mantenedor; las heredadas, el dueño de la organización.
func (s *Server) ownedLabel(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return uuid.Nil, false
	}
	list, err := s.labels.Effective(r.Context(), convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las etiquetas", err.Error())
		return uuid.Nil, false
	}
	for _, l := range list {
		if l.ID != id {
			continue
		}
		if l.Inherited && !s.authz.Can(r.Context(), actorOf(&u), authz.OrgSettings, authz.OrgRes(ref.Org.ID)) {
			s.deny(w, r, ref)
			return uuid.Nil, false
		}
		return id, true
	}
	s.notFound(w, r)
	return uuid.Nil, false
}

func (s *Server) labelEdit(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, ok := s.ownedLabel(w, r, ref, u)
	if !ok {
		return
	}
	code, to := "etiq-ok", ref.Base()+"/etiquetas"
	in := labelInput(r)
	if !s.can(r.Context(), &u, authz.ProjectSettings, ref) {
		list, err := s.labels.Effective(r.Context(), convProject(ref))
		if err != nil || !slices.ContainsFunc(list, func(l labels.Label) bool { return l.ID == id && l.Name == strings.TrimSpace(in.Name) }) {
			s.deny(w, r, ref) // cambiar el nombre es de quien mantiene
			return
		}
	}
	l, err := s.labels.Update(r.Context(), convProject(ref), id, in)
	if err != nil {
		code = flashFor(err)
	} else if l.Regrouped {
		to += "?dobles=" + l.ID.String()
	}
	s.setFlash(w, code)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// avisoDobles añade al aviso, tras renombrar o fusionar una etiqueta (`?dobles=`), cuántos issues quedaron con dos de su grupo y
// el enlace a la búsqueda que los lista. Va en la dirección y no en la cookie del aviso: con nombres largos no cabría.
func (s *Server) avisoDobles(r *http.Request, ref ProjectRef, vm *LabelsVM) {
	id, err := uuid.Parse(r.URL.Query().Get("dobles"))
	if err != nil || !vm.CanEdit && !vm.CanEditOrg {
		return
	}
	// Al fusionar solo cambian las de este proyecto; al renombrar una de la organización, también las de los demás.
	d, err := s.labels.Doubled(r.Context(), convProject(ref), id, vm.CanEditOrg && !r.URL.Query().Has("fusion"))
	if err != nil {
		s.logErr(r, err)
		return
	}
	if d.Issues == 0 && d.Elsewhere == 0 {
		return
	}
	var parts []string
	if vm.Flash != "" {
		parts = append(parts, strings.TrimSuffix(vm.Flash, ".")+".")
	}
	parts = append(parts, countLabel(d.Issues, "issue queda", "issues quedan")+" con dos etiquetas del mismo grupo; no se les quitó ninguna.")
	if d.Elsewhere > 0 {
		parts = append(parts, "En otros proyectos de la organización hay "+strconv.Itoa(d.Elsewhere)+" más.")
	}
	if d.Partial {
		parts = append(parts, "La búsqueda lista los de los valores más usados.")
	}
	vm.Flash, vm.FlashKind = strings.Join(parts, " "), "aviso"
	if d.Query != "" {
		vm.Flash += ui.FlashLinkSep + issuesHref(ref.Base()+"/issues", d.Query)
	}
}

func (s *Server) labelDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, ok := s.ownedLabel(w, r, ref, u)
	if !ok {
		return
	}
	code := "etiq-borra"
	remove := s.labels.Trash
	if s.can(r.Context(), &u, authz.ProjectSettings, ref) {
		remove = s.labels.Delete
	}
	if err := remove(r.Context(), convProject(ref), authz.ActorOf(u), id); err != nil {
		code = flashFor(err)
	}
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/etiquetas", http.StatusSeeOther)
}
