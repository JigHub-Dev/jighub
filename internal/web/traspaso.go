package web

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Traspasar un proyecto a otra dueña (docs/diseno/traspaso-de-proyecto.md) y seguir la dirección vieja hasta la nueva.

// TransferVM es la pantalla de traspaso.
type TransferVM struct {
	ProjectSettingsVM
	Preview  accounts.TransferPreview
	Targets  []store.Organization // a las que puede llevarlo quien mira
	Archived bool
}

// Losses son las líneas de lo que se borra o deja de tener acceso, solo las que aplican a este proyecto.
func (vm TransferVM) Losses() []string {
	var out []string
	if len(vm.Preview.Teams) > 0 {
		var names []string
		for _, t := range vm.Preview.Teams {
			names = append(names, t.Slug)
		}
		out = append(out, "El acceso de estos equipos: "+strings.Join(names, ", ")+".")
	}
	if len(vm.Preview.Secrets) > 0 {
		out = append(out, "Los secretos de tareas del proyecto, que hay que volver a escribir en el destino: "+strings.Join(vm.Preview.Secrets, ", ")+".")
	}
	n := vm.Preview.Losses
	count := func(k int32, one, many string) {
		switch {
		case k == 1:
			out = append(out, one)
		case k > 1:
			out = append(out, strings.ReplaceAll(many, "N", strconv.Itoa(int(k))))
		}
	}
	count(n.Agents, "El acceso de un agente de "+vm.Ref.Org.Slug+".", "El acceso de N agentes de "+vm.Ref.Org.Slug+".")
	count(n.Runners, "La asignación de un runner.", "La asignación de N runners.")
	count(n.CiPolicies, "Una política de identidad de CI.", "N políticas de identidad de CI.")
	count(n.Webhooks, "Un webhook del proyecto.", "N webhooks del proyecto.")
	count(n.Mirrors, "El espejo con su repositorio de origen y su credencial.", "N espejos y sus credenciales.")
	count(n.DeployKeys, "La llave SSH del proyecto.", "N llaves SSH del proyecto.")
	count(n.Automations, "Una automatización.", "N automatizaciones.")
	count(n.Sites, "El sitio web publicado: se apaga y se vuelve a encender desde Ajustes, con la dirección nueva.", "N sitios web publicados.")
	count(n.BoardCards, "La tarjeta de un issue en un tablero de "+vm.Ref.Org.Slug+".", "N tarjetas de sus issues en tableros de "+vm.Ref.Org.Slug+".")
	return out
}

func (s *Server) transferPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "avanzado", "Traspasar")
	if !ok {
		return
	}
	ctx := r.Context()
	preview, err := s.accounts.PreviewTransfer(ctx, c, ref.Project)
	if accounts.KindOf(err) == accounts.KindForbidden {
		s.fail(w, r, http.StatusForbidden, "Traspasar es de quien es dueño de la organización", "Pídeselo a un dueño de "+ref.Org.Slug+".")
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos cargar el traspaso", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	vm := TransferVM{ProjectSettingsVM: base, Preview: preview, Archived: ref.Project.ArchivedAt.Valid}
	for _, o := range s.derivableOrgs(ctx, *u) {
		if o.ID == ref.Org.ID {
			continue
		}
		if ok, err := s.accounts.CanReceive(ctx, c, o.ID); err == nil && ok {
			vm.Targets = append(vm.Targets, o)
		}
	}
	s.render(w, r, http.StatusOK, transferPage(vm))
}

func (s *Server) transferPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) || !s.requireConfirmed(w, r, *u) {
		return
	}
	back := ref.Base() + "/ajustes/traspasar"
	dest, err := s.q.GetOrgBySlug(r.Context(), formVal(r, "destino"))
	if err != nil {
		s.avisoSet(w, "aviso", "Elige a quién se lo pasas.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	p, err := s.accounts.TransferProject(r.Context(), c, ref.Project, dest, formVal(r, "confirmar"))
	if err != nil {
		s.finish(w, r, back, err, "")
		return
	}
	s.cache.drop("")
	msg := "«" + p.Name + "» ahora es de " + dest.Slug + "."
	if p.Visibility != ref.Project.Visibility {
		msg += " Era interno y quedó privado."
	}
	s.avisoSet(w, "ok", msg)
	http.Redirect(w, r, ProjectRef{Org: dest, Project: p}.Base(), http.StatusSeeOther)
}

// movedProject manda la dirección de antes de un proyecto traspasado a la de ahora, solo a quien puede verlo: a los demás no
// se les dice que existe. Solo lecturas; una escritura a la dirección vieja no se repite sola en otro sitio. Devuelve si
// respondió.
func (s *Server) movedProject(w http.ResponseWriter, r *http.Request, org store.Organization, actor authz.Actor) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	p, _, ok := accounts.MovedProject(r.Context(), s.q, s.authz, org.ID, r.PathValue("proj"), actor)
	if !ok {
		return false
	}
	dest, err := s.q.GetOrg(r.Context(), p.OrgID) // las organizaciones son de la instalación
	if err != nil {
		return false
	}
	target := "/" + dest.Slug + "/" + p.Slug
	// «/{org}/{proj}/resto»: se conserva el resto tal como llegó.
	if parts := strings.SplitN(r.URL.EscapedPath(), "/", 4); len(parts) == 4 {
		target += "/" + parts[3]
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	w.Header().Set("Cache-Control", "no-store") // puede volver a su dueña de antes, y entonces la dirección vieja es la buena
	http.Redirect(w, r, target, http.StatusTemporaryRedirect)
	return true
}
