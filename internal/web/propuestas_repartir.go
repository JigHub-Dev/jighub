package web

// Repartir una propuesta desde su página (proposals/repartir.go). Lo hace quien puede editarla y proponer en el proyecto;
// las reglas y los topes los pone el servicio.

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Los campos del formulario: «archivo:<ruta>» lleva el número de su grupo (0: se queda) y «titulo-<n>», el título del grupo.
const (
	splitFileField  = "archivo:"
	splitTitleField = "titulo-"
)

// PropSplitVM es el formulario de reparto. Titles tiene una entrada por grupo que se puede usar.
type PropSplitVM struct {
	Page            Page
	Base, Alert     string
	Number, Version int
	Files           []PropSplitRow
	Titles          []string
	Chained         bool
}

// PropSplitRow es un archivo y el grupo al que va (0: se queda).
type PropSplitRow struct {
	Path  string
	Group int
}

// splitLoad es la propuesta que u puede repartir ahora. Si no puede, ya respondió.
func (s *Server) splitLoad(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) (proposals.Proposal, bool) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return pr, false
	}
	if !s.canEditProp(r.Context(), ref, u, pr) || !s.can(r.Context(), &u, authz.ProjectPropose, ref) ||
		pr.State != proposals.StateOpen || pr.PendingApproval != "" {
		s.deny(w, r, ref)
		return pr, false
	}
	return pr, true
}

func (s *Server) propSplitForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	pr, ok := s.splitLoad(w, r, ref, *u)
	if !ok {
		return
	}
	s.propSplitPage(w, r, ref, u, pr, "", http.StatusOK)
}

// propSplitPage pinta el formulario; tras un fallo, con lo que se había elegido.
func (s *Server) propSplitPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, pr proposals.Proposal, alert string, status int) {
	ctx := r.Context()
	number := "#" + strconv.Itoa(pr.Number)
	base := ref.Base() + "/propuestas/" + strconv.Itoa(pr.Number)
	pg, err := s.projectPage(ctx, ref, u, "propuestas", "Repartir "+number, Crumb{Label: "Propuestas", Href: ref.Base() + "/propuestas"},
		Crumb{Label: number, Href: base}, Crumb{Label: "Repartir"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	files, err := s.props.SplitFiles(ctx, pr)
	if err != nil {
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	vm := PropSplitVM{Page: pg, Base: base, Alert: alert, Number: pr.Number, Version: pr.Rev, Chained: r.PostFormValue("encadenar") != "",
		Titles: make([]string, min(proposals.MaxSplit, max(2, len(files))))}
	for i := range vm.Titles {
		vm.Titles[i] = r.PostFormValue(splitTitleField + strconv.Itoa(i+1))
	}
	for _, f := range files {
		g, _ := strconv.Atoi(r.PostFormValue(splitFileField + f.Path))
		vm.Files = append(vm.Files, PropSplitRow{Path: f.Path, Group: g})
	}
	s.render(w, r, status, propSplitView(vm))
}

// splitGroups lee los grupos del formulario; los que no tienen ni archivos ni título no cuentan.
func splitGroups(r *http.Request) []proposals.SplitGroup {
	var paths [proposals.MaxSplit][]string
	for field, v := range r.PostForm {
		path, found := strings.CutPrefix(field, splitFileField)
		if !found || len(v) == 0 {
			continue
		}
		if g, err := strconv.Atoi(v[0]); err == nil && g >= 1 && g <= proposals.MaxSplit {
			paths[g-1] = append(paths[g-1], path)
		}
	}
	var out []proposals.SplitGroup
	for i, in := range paths {
		title := strings.TrimSpace(r.PostFormValue(splitTitleField + strconv.Itoa(i+1)))
		if title != "" || len(in) > 0 {
			out = append(out, proposals.SplitGroup{Title: title, Paths: in})
		}
	}
	return out
}

func (s *Server) propSplit(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.splitLoad(w, r, ref, u)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "Formulario no admitido", "No se pudo leer el formulario.")
		return
	}
	version, _ := strconv.Atoi(r.PostFormValue("version"))
	in := proposals.SplitInput{Version: version, Chained: r.PostFormValue("encadenar") != "", Groups: splitGroups(r)}
	if _, err := s.props.Split(r.Context(), ref.Project, u, pr.Number, in); err != nil {
		if proposals.IsUserError(err) {
			s.propSplitPage(w, r, ref, &u, pr, err.Error(), limitStatus(w, r, err, statusRejected))
			return
		}
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	s.setFlash(w, "prop-repartida")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}
