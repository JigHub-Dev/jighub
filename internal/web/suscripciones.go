package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// «Mis suscripciones» (docs/diseno/mis-suscripciones.md): lo que la persona sigue o silencia, de todos sus proyectos. Solo sus
// filas; de lo que ya no puede leer no sale nada más que cuántas son. La primera parte de la ruta es «avisos»: en modo cloud ya
// corre viendo todas las organizaciones (rls.go).

const mySubsPath = "/avisos/suscripciones"

func mySubReason(ctx context.Context, key string) string {
	for _, m := range vbase.MySubReasons {
		if m.Key == key {
			return m.Label.T(ctx)
		}
	}
	return key
}

func mySubState(ctx context.Context, state string) string {
	switch state {
	case conv.SubSubscribed:
		return textos.EnjambreAccesoSubSiguiendo.T(ctx)
	case conv.SubMuted:
		return textos.EnjambreAccesoSubSilenciado.T(ctx)
	}
	return textos.EnjambreAccesoSubSilenciadoTodo.T(ctx)
}

// mySubProjects dice cuántas suscripciones tiene la persona en cada proyecto (issues, propuestas, discusiones y lo que sigue
// de sus categorías y etiquetas, que también devuelve) y cuáles de esos proyectos puede leer.
func (s *Server) mySubProjects(ctx context.Context, u store.User) (map[uuid.UUID]int, map[uuid.UUID]vbase.ProjectRef, []conv.MyTopicFollow, error) {
	counts, err := s.conv.MySubscriptionProjects(ctx, u.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	topics, err := s.conv.MyTopicFollows(ctx, u.ID)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, t := range topics {
		counts[t.Project]++
	}
	ids := make([]uuid.UUID, 0, len(counts))
	for id := range counts {
		ids = append(ids, id)
	}
	visible, err := s.authz.VisibleAmong(ctx, actorOf(&u), ids)
	if err != nil {
		return nil, nil, nil, err
	}
	orgs, err := s.orgsOf(ctx, visible)
	if err != nil {
		return nil, nil, nil, err
	}
	refs := map[uuid.UUID]vbase.ProjectRef{}
	for _, p := range visible {
		if org, ok := orgs[p.OrgID]; ok {
			refs[p.ID] = vbase.ProjectRef{Org: org, Project: p}
		}
	}
	return counts, refs, topics, nil
}

func mySubsHref(project, state, reason string, page int) string {
	q := url.Values{}
	for k, v := range map[string]string{"proyecto": project, "estado": state, "motivo": reason} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if page > 1 {
		q.Set("pagina", strconv.Itoa(page))
	}
	if len(q) == 0 {
		return mySubsPath
	}
	return mySubsPath + "?" + q.Encode()
}

func (s *Server) mySubsPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	counts, refs, topics, err := s.mySubProjects(ctx, u)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSubNoLeimos.T(r.Context()), err.Error())
		return
	}
	q := r.URL.Query()
	vm := vbase.MySubsVM{Project: q.Get("proyecto"), State: q.Get("estado"), Reason: q.Get("motivo")}
	if vm.State != conv.SubSubscribed && vm.State != conv.SubMuted {
		vm.State = ""
	}
	if !slices.ContainsFunc(vbase.MySubReasons, func(m struct {
		Key   string
		Label idioma.Texto
	}) bool {
		return m.Key == vm.Reason
	}) {
		vm.Reason = ""
	}
	vm.PageNum, _ = strconv.Atoi(q.Get("pagina"))
	vm.PageNum = min(max(vm.PageNum, 1), conv.MySubsMaxPage)

	f := conv.MySubscriptionsFilter{State: vm.State, Reason: vm.Reason}
	for id, n := range counts {
		ref, ok := refs[id]
		if !ok {
			vm.Hidden += n
			continue
		}
		name := ui.FullName(ref.Org.Slug, ref.Project.Slug)
		vm.Projects = append(vm.Projects, name)
		if vm.Project == "" || vm.Project == name {
			f.Projects = append(f.Projects, id)
			if s.canModerate(ctx, &u, ref) {
				f.Moderates = append(f.Moderates, id)
			}
		}
	}
	slices.Sort(vm.Projects)
	vm.CanClean = vm.Hidden > 0 && !authz.Narrowed(ctx, u.ID)

	list, total, err := s.conv.MySubscriptions(ctx, u.ID, f, conv.MySubsPageSize, (vm.PageNum-1)*conv.MySubsPageSize)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSubNoLeimos.T(r.Context()), err.Error())
		return
	}
	if len(list) == 0 && vm.PageNum > 1 { // se quitó la última de la página
		http.Redirect(w, r, mySubsHref(vm.Project, vm.State, vm.Reason, 1), http.StatusSeeOther)
		return
	}
	vm.Total = total
	for _, m := range list {
		ref := refs[m.Project]
		label, short, path, title := s.conv.SubjectTitle(ctx, m.Project, m.Kind, m.Key)
		what := label + " " + short
		if m.Kind == "discussion" {
			what = short // su referencia ya dice «discusión»
		}
		if idioma.Actual(ctx) != idioma.ES {
			what = subjectName(ctx, m.Kind, m.Key, what)
		}
		row := vbase.MySubRow{
			Value: m.Project.String() + "|" + m.Kind + "|" + m.Key,
			What:  what, Title: title, Project: ui.FullName(ref.Org.Slug, ref.Project.Slug),
			State: mySubState(ctx, m.State), Reason: mySubReason(ctx, m.Reason), At: m.UpdatedAt,
		}
		switch {
		case m.Kind == "issue" && secciones.Off(ref.Project, secciones.Issues):
			row.Title, row.Missing = "", textos.EnjambreAccesoSubIssuesApagados.T(ctx)
		case m.Kind == "discussion" && !ref.Project.DiscussionsOn:
			row.Title, row.Missing = "", textos.EnjambreAccesoSubDiscusionesApagadas.T(ctx)
		case path != "":
			row.Href = ref.Base() + path
		}
		vm.Rows = append(vm.Rows, row)
	}
	// Lo que se sigue de categorías y etiquetas siempre es «siguiendo» y «a mano».
	if (vm.State == "" || vm.State == conv.SubSubscribed) && (vm.Reason == "" || vm.Reason == conv.ReasonManual) {
		for _, t := range topics {
			ref, ok := refs[t.Project]
			if !ok {
				continue
			}
			name := ui.FullName(ref.Org.Slug, ref.Project.Slug)
			if vm.Project != "" && vm.Project != name {
				continue
			}
			row := vbase.MySubTopic{Value: t.Project.String() + "|" + t.Kind + "|" + t.ID.String(), What: textos.EnjambreAccesoSubCategoria.T(ctx, categoryText(ctx, t.Name)), Project: name}
			query := "?categoria="
			if t.Kind == "label" {
				row.What, query = textos.EnjambreAccesoSubEtiqueta.T(ctx, t.Name), "?etiqueta="
			}
			if ref.Project.DiscussionsOn {
				row.Href = ref.Base() + "/discusiones" + query + url.QueryEscape(t.Key)
			} else {
				row.Missing = textos.EnjambreAccesoSubDiscusionesApagadas.T(ctx)
			}
			vm.Topics = append(vm.Topics, row)
		}
	}
	vm.Back = mySubsHref(vm.Project, vm.State, vm.Reason, vm.PageNum)
	if vm.PageNum > 1 {
		vm.Prev = mySubsHref(vm.Project, vm.State, vm.Reason, vm.PageNum-1)
	}
	if vm.PageNum < conv.MySubsMaxPage && vm.PageNum*conv.MySubsPageSize < total {
		vm.Next = mySubsHref(vm.Project, vm.State, vm.Reason, vm.PageNum+1)
	}
	vm.Page = s.liteUser(w, r, &u, "avisos", textos.EnjambreAccesoMisSuscripciones.T(ctx), vbase.Crumb{Label: textos.BarraAvisos.T(ctx), Href: "/avisos"}, vbase.Crumb{Label: textos.EnjambreAccesoMisSuscripciones.T(ctx)})
	s.render(w, r, http.StatusOK, vbase.MySubsView(vm))
}

// mySubRefs lee las casillas marcadas; false: el envío no es de este formulario.
func mySubRefs(values []string) ([]conv.SubRef, bool) {
	if len(values) > conv.MySubsMaxBulk {
		return nil, false
	}
	refs := make([]conv.SubRef, 0, len(values))
	for _, v := range values {
		parts := strings.Split(v, "|")
		if len(parts) != 3 {
			return nil, false
		}
		id, err := uuid.Parse(parts[0])
		if err != nil {
			return nil, false
		}
		refs = append(refs, conv.SubRef{Project: id, Kind: parts[1], Key: parts[2]})
	}
	return refs, true
}

func (s *Server) mySubsDo(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.EnjambreAccesoFormularioIlegible.T(r.Context()), err.Error())
		return
	}
	back := r.PostForm.Get("volver")
	if !strings.HasPrefix(back, mySubsPath+"?") {
		back = mySubsPath
	}
	back = local(back, mySubsPath)
	refs, ok := mySubRefs(r.PostForm["s"])
	if !ok {
		s.fail(w, r, http.StatusBadRequest, textos.EnjambreAccesoFormularioIlegible.T(ctx), textos.EnjambreAccesoMarcaComoMucho.T(ctx, conv.MySubsMaxBulk))
		return
	}
	var n int
	var err error
	var done idioma.Con1[int]
	switch r.PostForm.Get("accion") {
	case "quitar":
		n, err = s.conv.RemoveMySubscriptions(ctx, u.ID, refs)
		done = textos.EnjambreAccesoSubDejadas
	case "silenciar":
		n, err = s.conv.MuteMySubscriptions(ctx, u.ID, refs)
		done = textos.EnjambreAccesoSubSilenciadas
	case "dejar-temas":
		topics, good := mySubRefs(r.PostForm["t"])
		if !good {
			s.fail(w, r, http.StatusBadRequest, textos.EnjambreAccesoFormularioIlegible.T(ctx), textos.EnjambreAccesoMarcaComoMucho.T(ctx, conv.MySubsMaxBulk))
			return
		}
		n, err = s.conv.RemoveMyTopicFollows(ctx, u.ID, topics)
		done = textos.EnjambreAccesoSubDejadas
	case "limpiar":
		if authz.Narrowed(ctx, u.ID) {
			s.avisoSet(w, "error", textos.EnjambreAccesoSubSoloUnaOrgQuitarlas.T(ctx))
			http.Redirect(w, r, back, http.StatusSeeOther)
			return
		}
		counts, readable, _, perr := s.mySubProjects(ctx, u)
		if perr != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSubNoLeimos.T(ctx), perr.Error())
			return
		}
		var gone []uuid.UUID
		for id := range counts {
			if _, ok := readable[id]; !ok {
				gone = append(gone, id)
			}
		}
		n, err = s.conv.RemoveMySubscriptionsIn(ctx, u.ID, gone)
		if err == nil {
			var left int
			left, err = s.conv.RemoveMyTopicFollowsIn(ctx, u.ID, gone)
			n += left
		}
		done = textos.EnjambreAccesoSubQuitadas
	default:
		s.fail(w, r, http.StatusBadRequest, textos.EnjambreAccesoFormularioIlegible.T(ctx), textos.EnjambreAccesoAccionNoExiste.T(ctx))
		return
	}
	switch {
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreAccesoSubNoCambiamos.T(ctx), err.Error())
		return
	case n == 0:
		s.avisoSet(w, "error", textos.EnjambreAccesoSubNadaCambio.T(ctx))
	default:
		s.avisoSet(w, "ok", done.T(ctx, n))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}
