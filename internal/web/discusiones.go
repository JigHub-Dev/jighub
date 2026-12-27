package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/participantes"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/visitas"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// Discusiones: un foro ligero por proyecto con categorías. Cada discusión es un sujeto del módulo de conversación
// (tipo «discussion»): su texto es la descripción y las respuestas son comentarios con hilos de un nivel, con la misma
// edición con historial, reacciones y menciones que el resto.

func (s *Server) registerDiscusiones(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/discusiones", s.textGate(s.project(s.discussionList)))
	p.HandleFunc("GET /{org}/{proj}/discusiones/nueva", s.project(s.discussionNew))
	p.HandleFunc("GET /{org}/{proj}/discusiones/parecidas", s.project(s.duplicateDiscussions)) // duplicados.go
	p.HandleFunc("POST /{org}/{proj}/discusiones", s.project(s.writer(authz.ProjectComment, s.discussionCreate)))
	p.HandleFunc("GET /{org}/{proj}/discusiones/{n}", s.project(s.discussionView))
	p.HandleFunc("GET /{org}/{proj}/vivo/discussion/{n}", s.project(s.liveObject("discussion")))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/comentarios", s.project(s.writer(authz.ProjectComment, s.discussionComment)))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/estado", s.project(s.writer(authz.ProjectComment, s.discussionState)))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/respuesta", s.project(s.writer(authz.ProjectComment, s.discussionAnswer)))
	p.HandleFunc("GET /{org}/{proj}/discusiones/{n}/reportar", s.project(s.reportDiscussionForm))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/reportar", s.project(s.reportDiscussionPost))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/suscripcion", s.project(s.writer(authz.ProjectRead, s.discussionSubscription)))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/etiquetas", s.project(s.writer(authz.ProjectLand, s.discussionLabel))) // discusiones_etiquetas.go
	p.HandleFunc("POST /{org}/{proj}/discusiones-seguir", s.project(s.writer(authz.ProjectRead, s.discussionFollowTopic)))  // discusiones_temas.go
	p.HandleFunc("POST /{org}/{proj}/para-despues", s.project(s.writer(authz.ProjectRead, s.savedLaterDo)))                 // para_despues.go
	p.HandleFunc("POST /{org}/{proj}/discusiones-leidas", s.project(s.writer(authz.ProjectRead, s.discussionsMarkRead)))    // visitas.go
	p.HandleFunc("GET /{org}/{proj}/discusiones/-/importar", s.project(s.discussionImportForm))                             // discusiones_importar.go
	p.HandleFunc("POST /{org}/{proj}/discusiones/-/importar", s.project(s.discussionImportUpload))
	s.registerDiscusionesAvanzadas(p)
}

// discussionKind es el tipo de sujeto que se registra en el módulo de conversación.
func discussionKind() conv.Kind {
	return conv.Kind{
		Name: "discussion", Label: "discusión", Subscribable: true,
		Ref:  func(key string) string { return "discusión #" + key },
		Path: func(key string) string { return "/discusiones/" + key },
		Exists: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (bool, error) {
			n, err := strconv.Atoi(key)
			if err != nil {
				return false, nil
			}
			_, err = q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: projectID, Number: int32(n)})
			return err == nil, nil
		},
		Title: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) string {
			n, err := strconv.Atoi(key)
			if err != nil {
				return ""
			}
			d, err := q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: projectID, Number: int32(n)})
			if err != nil || d.Hidden {
				return ""
			}
			return d.Title
		},
		// Como Title, de muchas a la vez: la oculta existe, sin título.
		Found: func(ctx context.Context, q store.Querier, projectID uuid.UUID, keys []string) (map[string]string, error) {
			return conv.FoundByNumber(keys, func(key string) (int32, bool) {
				n, err := strconv.ParseInt(key, 10, 32)
				return int32(n), err == nil
			}, func(numbers []int32) (map[int32]string, error) {
				rows, err := q.DiscussionsFound(ctx, store.DiscussionsFoundParams{ProjectID: projectID, Numbers: numbers})
				titles := make(map[int32]string, len(rows))
				for _, r := range rows {
					titles[r.Number] = r.Title
				}
				return titles, err
			})
		},
		Locked: func(ctx context.Context, q store.Querier, projectID uuid.UUID, key string) (bool, error) {
			n, err := strconv.Atoi(key)
			if err != nil {
				return false, nil
			}
			d, err := q.GetDiscussion(ctx, store.GetDiscussionParams{ProjectID: projectID, Number: int32(n)})
			if errors.Is(err, pgx.ErrNoRows) {
				return false, nil
			}
			return d.Locked, err
		},
	}
}

func discussionSubject(ref vbase.ProjectRef, n int32) conv.Subject {
	return conv.Subject{Project: convProject(ref), Kind: "discussion", Key: strconv.Itoa(int(n))}
}

func parseNumber(r *http.Request) (int32, bool) {
	n, err := strconv.Atoi(r.PathValue("n"))
	return int32(n), err == nil && n > 0
}

// ---------- lista ----------

// closeReasonCode traduce el `motivo` escrito; uno que no conoce pasa tal cual y lo rechaza la comprobación.
func closeReasonCode(slug string) string {
	for _, m := range vtrabajo.CloseReasons {
		if m.Slug == slug {
			return m.Code
		}
	}
	return slug
}

// closeReasonOf es el motivo como se lee de una discusión cerrada; "" si sigue abierta o se cerró sin motivo.
func closeReasonOf(ctx context.Context, state string, reason *string) string {
	if state != "cerrada" || reason == nil {
		return ""
	}
	return vtrabajo.CloseReasonText(ctx, *reason)
}

const discPageSize = 25

func (s *Server) discussionList(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	vm := vtrabajo.DiscussionsVM{Ref: ref, LoggedIn: u != nil, Active: r.URL.Query().Get("categoria"), State: r.URL.Query().Get("estado"), Text: strings.TrimSpace(r.URL.Query().Get("q")), Sort: r.URL.Query().Get("orden"), AgentFilter: agentFilterOf(r)}
	if utf8.RuneCountInString(vm.Text) > orgAllDiscText { // el mismo largo que en la lista de la organización
		vm.Text = string([]rune(vm.Text)[:orgAllDiscText])
	}
	vm.Page = s.lite(w, r, ref, u, "discusiones", textos.IssuesDDiscTitulo.T(ctx), vbase.Crumb{Label: textos.IssuesDDiscTitulo.T(ctx)})
	vm.CanModerate = s.canModerate(ctx, u, ref)
	vm.CanSettings = vm.Page.CanSettings
	if vm.State != "abierta" && vm.State != "cerrada" {
		vm.State = ""
	}
	if vm.Sort != "votos" {
		vm.Sort = ""
	}
	vm.Author = strings.TrimPrefix(strings.TrimSpace(r.URL.Query().Get("autor")), "@")
	if u != nil {
		vm.Me = u.Handle
	}
	answered := ""
	switch r.URL.Query().Get("respuesta") {
	case "sin":
		vm.Answer, answered = "sin", "no"
	case "con":
		vm.Answer, answered = "con", "si"
	}
	s.com.SweepInactive(ctx, ref.Project, s.conv, convProject(ref)) // avisa y cierra las que llevan tiempo quietas, antes de listar
	reason := closeReasonCode(r.URL.Query().Get("motivo"))
	if community.CloseReasonLabel(reason) == "" {
		reason = ""
	} else { // solo las cerradas tienen motivo
		vm.Reason, vm.State = r.URL.Query().Get("motivo"), "cerrada"
	}
	if ref.Project.Visibility == authz.VisPublic && s.announceFeeds(ctx) {
		vm.FeedHref = ref.Base() + "/discusiones.atom"
	}
	cats, err := s.com.Categories(ctx, ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoLeerCategorias.T(ctx), err.Error())
		return
	}
	known := map[string]bool{}
	for _, c := range cats {
		known[c.Slug] = true
		vm.Questions = vm.Questions || c.Kind == community.CatQuestion
		if c.Archived && c.Slug != vm.Active { // una archivada solo sale en la barra mientras se mira
			continue
		}
		vm.Cats = append(vm.Cats, vbase.CatVM{Slug: c.Slug, Name: categoryText(ctx, c.Name), Help: categoryText(ctx, c.Description), Kind: c.Kind})
	}
	if !known[vm.Active] {
		vm.Active = ""
	}
	if vm.FeedHref != "" && vm.Active != "" { // mirando una categoría, su canal
		vm.FeedHref += "?categoria=" + url.QueryEscape(vm.Active)
	}
	for _, c := range cats {
		if u != nil && c.Slug == vm.Active {
			if vm.FollowsCat, err = s.conv.FollowsCategory(ctx, c.ID, u.ID); err != nil {
				s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoLeerAvisos.T(ctx), err.Error())
				return
			}
		}
	}
	if vm.AllLabels, err = s.labels.Effective(ctx, convProject(ref)); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoLeerEtiquetas.T(ctx), err.Error())
		return
	}
	if name := strings.TrimSpace(r.URL.Query().Get("etiqueta")); name != "" {
		vm.Label = currentLabelName(vm.AllLabels, name)
	}
	if u != nil && vm.Label != "" {
		followed, err := s.conv.FollowedLabels(ctx, ref.Project.ID, u.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoLeerAvisos.T(ctx), err.Error())
			return
		}
		for _, l := range vm.AllLabels {
			vm.FollowsTag = vm.FollowsTag || strings.EqualFold(l.Name, vm.Label) && followed[l.ID]
		}
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	page = max(page, 1)
	filter, parseErr := codesearch.ParseDiscussionQuery(vm.Text)
	var rows []store.ListDiscussionsRow
	if parseErr == nil && !filter.Qualified { // texto a secas: la consulta de siempre
		rows, err = s.q.ListDiscussions(ctx, store.ListDiscussionsParams{ProjectID: ref.Project.ID, Category: vm.Active, State: vm.State, ShowHidden: vm.CanModerate, Query: likeEscapeWeb(vm.Text), Sort: vm.Sort, HideAgents: vm.AgentFilter.On, Label: vm.Label, Reason: reason, Answered: answered, Author: vm.Author, Needle: vm.Text, Limit: discPageSize, Offset: int32((page - 1) * discPageSize)})
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoLeerDiscusiones.T(ctx), err.Error())
			return
		}
		total, err := s.q.CountDiscussions(ctx, store.CountDiscussionsParams{ProjectID: ref.Project.ID, Category: vm.Active, State: vm.State, ShowHidden: vm.CanModerate, Query: likeEscapeWeb(vm.Text), HideAgents: vm.AgentFilter.On, Label: vm.Label, Reason: reason, Answered: answered, Author: vm.Author})
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoLeerDiscusiones.T(ctx), err.Error())
			return
		}
		vm.Total = int(total)
	} else {
		rows, vm.Total, vm.Problem = s.filteredDiscussions(ctx, ref, u, filter, parseErr, codesearch.DiscussionParams{State: vm.State, Answered: answered,
			Author: vm.Author, Category: vm.Active, Label: vm.Label, Reason: reason, HideAgents: vm.AgentFilter.On, ByVotes: vm.Sort == "votos"}, page)
	}
	if parseErr == nil {
		vm.Saved = s.savedViewsBar(r, u, issues.ViewDiscussions, discSavedSearch(vm, filter))
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Page.Flash, vm.Page.FlashKind = text, kind
	}
	keys := make([]string, len(rows))
	for i, d := range rows {
		keys[i] = strconv.Itoa(int(d.Number))
	}
	counts, err := s.conv.Counts(ctx, convProject(ref), "discussion", keys)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoLeerComentarios.T(ctx), err.Error())
		return
	}
	applied, err := s.labels.ForSubjects(ctx, convProject(ref), "discussion", keys)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoLeerEtiquetas.T(ctx), err.Error())
		return
	}
	for i, d := range rows {
		vm.Rows = append(vm.Rows, vtrabajo.DiscRow{Number: d.Number, Title: d.Title, Href: ref.Base() + "/discusiones/" + keys[i], Category: categoryText(ctx, d.CategoryName), Author: d.AuthorName, AuthorAgent: s.esAgente(ctx, d.AuthorName), AuthorID: d.AuthorID,
			Comments: counts[keys[i]], Answered: d.Answered, Closed: d.State == "cerrada", Locked: d.Locked, Pinned: d.Pinned, Hidden: d.Hidden,
			Question: d.CategoryKind == community.CatQuestion, Votes: int(d.Votes), Poll: d.Poll, At: d.LastActivityAt.Time, Labels: applied[keys[i]],
			Reason: closeReasonOf(ctx, d.State, d.CloseReason), Snippet: d.Snippet})
		if d.ConvertedIssue != nil {
			vm.Rows[len(vm.Rows)-1].Issue = int(*d.ConvertedIssue)
		}
	}
	unseen := s.unseenIn(ctx, ref, u, "discussion")
	vm.HasUnseen = len(unseen) > 0
	for i := range vm.Rows {
		vm.Rows[i].Unseen = unseen[int(vm.Rows[i].Number)]
	}
	link := func(p int) string {
		q := []string{}
		if vm.Active != "" {
			q = append(q, "categoria="+vm.Active)
		}
		if vm.State != "" {
			q = append(q, "estado="+vm.State)
		}
		if vm.Reason != "" {
			q = append(q, "motivo="+vm.Reason)
		}
		if vm.Answer != "" {
			q = append(q, "respuesta="+vm.Answer)
		}
		if vm.Author != "" {
			q = append(q, "autor="+url.QueryEscape(vm.Author))
		}
		if vm.Text != "" {
			q = append(q, "q="+url.QueryEscape(vm.Text))
		}
		if vm.Sort != "" {
			q = append(q, "orden="+vm.Sort)
		}
		if vm.AgentFilter.On {
			q = append(q, vbase.AgentsParam+"="+vbase.AgentsHide)
		}
		if vm.Label != "" {
			q = append(q, "etiqueta="+url.QueryEscape(vm.Label))
		}
		if p > 1 {
			q = append(q, "pagina="+strconv.Itoa(p))
		}
		if len(q) == 0 {
			return ref.Base() + "/discusiones"
		}
		return ref.Base() + "/discusiones?" + strings.Join(q, "&")
	}
	if page > 1 {
		vm.Prev = link(page - 1)
	}
	if page*discPageSize < vm.Total {
		vm.Next = link(page + 1)
	}
	if vm.Text == "" && vm.State == "" && vm.Label == "" && vm.Answer == "" && vm.Author == "" {
		pathq := listCanonical(ref.Base()+"/discusiones", r.URL.Query())
		full := ui.FullName(ref.Org.Slug, ref.Project.Slug)
		vm.Meta = s.metaProject(ctx, ref, u, "website", textos.IssuesDDiscDe.T(ctx, full), textos.IssuesDDiscMetaDesc.T(ctx, full), pathq)
	}
	s.render(w, r, http.StatusOK, vtrabajo.DiscussionListView(vm))
}

// likeEscapeWeb evita que % y _ del texto escrito funcionen como comodines en ILIKE.
func likeEscapeWeb(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ---------- nueva ----------

func (s *Server) discussionNew(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !ref.Project.DiscussionsOn || discussionsLocked(ref.Project) || !s.can(ctx, u, authz.ProjectComment, ref) {
		why := textos.IssuesDDiscNoPuedesAbrirPorque.T(ctx)
		if vbase.Blocked(ctx, ref.Project.ID) {
			why = textos.ProyectoVariosBloqueado.T(ctx)
		}
		s.fail(w, r, http.StatusForbidden, textos.IssuesDDiscNoPuedesAbrir.T(ctx), why)
		return
	}
	vm := s.discussionFormVM(w, r, ref, u, r.URL.Query().Get("categoria"))
	// Lo que llega escrito en la dirección («Abrir discusión» desde unas líneas); abrirla sigue pidiendo enviar el formulario.
	q := r.URL.Query()
	vm.Title, vm.Body = q.Get("titulo"), q.Get("cuerpo")
	vm.PreloadTemplate()
	s.render(w, r, http.StatusOK, vtrabajo.DiscussionFormView(vm))
}

// discussionFormVM arma el formulario vacío con la categoría pedida o, si no se ofrece, «general» (o la primera, que es la que
// enseña el navegador).
func (s *Server) discussionFormVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, asked string) vtrabajo.DiscussionFormVM {
	ctx := r.Context()
	cats, _ := s.com.Categories(ctx, ref.Project.ID)
	mod := s.canModerate(ctx, u, ref)
	vm := vtrabajo.DiscussionFormVM{Ref: ref}
	for _, c := range cats {
		if (c.Kind == community.CatAnnouncement && !mod) || c.Archived {
			continue
		}
		vm.Cats = append(vm.Cats, vbase.CatVM{Slug: c.Slug, Name: categoryText(ctx, c.Name), Help: categoryText(ctx, c.Description), Kind: c.Kind})
	}
	offered := func(slug string) bool {
		return slices.ContainsFunc(vm.Cats, func(c vbase.CatVM) bool { return c.Slug == slug })
	}
	switch {
	case offered(asked):
		vm.Selected = asked
	case offered("general"):
		vm.Selected = "general"
	case len(vm.Cats) > 0:
		vm.Selected = vm.Cats[0].Slug
	}
	templates := s.discussionTemplates(ctx, ref, u)
	vm.Templates = templates.list
	if mod {
		vm.Warnings = slices.Clone(templates.warnings)
		for _, t := range templates.list {
			// Una heredada para una categoría que aquí no hay no es un error de este proyecto.
			if t.From == "" && !slices.ContainsFunc(cats, func(c store.DiscussionCategory) bool { return c.Slug == t.Category }) {
				vm.Warnings = append(vm.Warnings, issues.Warning{Source: t.Path, Problems: []string{textos.IssuesDDiscSinCategoria.T(ctx, t.Category)}})
			}
		}
	}
	vm.Welcome = s.welcomeFor(ctx, ref, u, "", "", false)
	vm.Page = s.lite(w, r, ref, u, "discusiones", textos.IssuesDDiscNueva.T(ctx), vbase.Crumb{Label: textos.IssuesDDiscTitulo.T(ctx), Href: ref.Base() + "/discusiones"}, vbase.Crumb{Label: textos.IssuesDDiscMigaNueva.T(ctx)})
	return vm
}

func (s *Server) discussionCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	if !s.formOrFail(w, r) {
		return
	}
	if r.PostFormValue("usar_plantilla") != "" {
		// Solo vuelve a pintar el formulario con lo escrito: no abre nada.
		if !ref.Project.DiscussionsOn {
			s.notFound(w, r)
			return
		}
		vm := s.discussionFormVM(w, r, ref, &u, formVal(r, "categoria"))
		vm.Typed(r)
		vm.UseTemplate(ctx)
		s.render(w, r, http.StatusOK, vtrabajo.DiscussionFormView(vm))
		return
	}
	body := strings.TrimSpace(r.PostFormValue("texto"))
	if body == "" {
		s.discussionFormFail(w, r, ref, u, errString(textos.IssuesDDiscEscribeAlgo.T(ctx)))
		return
	}
	if len(body) > conv.MaxBody { // antes de abrirla: si no, quedaría una discusión sin texto
		s.discussionFormFail(w, r, ref, u, errString(idioma.Mensaje(ctx, conv.ErrTooLong)))
		return
	}
	sub := conv.Subject{Project: convProject(ref), Kind: "discussion"}
	// Antes de abrir la transacción: leer el texto puede salir del proceso.
	opening, err := conv.ReadOpening(ctx, s.conv.PinOpening(ctx, sub, body))
	if err != nil {
		s.discussionFormFail(w, r, ref, u, err)
		return
	}
	d, err := s.com.OpenDiscussion(ctx, community.NewDiscussion{Project: ref.Project, Author: u, Category: formVal(r, "categoria"), Title: r.PostFormValue("titulo"), IsMaintainer: s.canModerate(ctx, &u, ref), PollOptions: strings.Split(r.PostFormValue("opciones"), "\n"), PollCloses: r.PostFormValue("cierra"), PollMultiple: r.PostFormValue("varias") != "", BodyBytes: len(body), Body: body,
		// El texto entra con la discusión, y quien la abre la sigue.
		InTx: func(ctx context.Context, q *store.Queries, d store.Discussion) error {
			sub.Key = strconv.Itoa(int(d.Number))
			return s.conv.OpenIn(ctx, q, sub, convActor(u), opening)
		}})
	if conv.IsHeld(err) { // primeras.go: espera a que la aprueben
		s.answerHeld(w, r, err)
		return
	}
	if err != nil {
		s.discussionFormFail(w, r, ref, u, comErr(err))
		return
	}
	s.conv.Announce(ctx, discussionSubject(ref, d.Number), convActor(u), conv.OccurredDiscussionOpened)
	http.Redirect(w, r, ref.Base()+"/discusiones/"+strconv.Itoa(int(d.Number)), http.StatusSeeOther)
}

// ---------- ver ----------

func (s *Server) discussionView(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	n, ok := parseNumber(r)
	if !ok || !ref.Project.DiscussionsOn {
		s.notFound(w, r)
		return
	}
	// Primero lo que dice si hay página y cuál; todo junto (db.Juntas).
	var d store.Discussion
	var cat store.DiscussionCategory
	var errFound error
	var mod, readable bool
	var moved issues.Moved
	var stayed bool
	_, original := r.URL.Query()["original"]
	_ = db.Juntas(ctx,
		func(ctx context.Context) error {
			d, cat, errFound = s.com.DiscussionByNumber(ctx, ref.Project.ID, n)
			return nil
		},
		func(ctx context.Context) error { mod = s.canModerate(ctx, u, ref); return nil },
		func(ctx context.Context) error {
			if original {
				return nil
			}
			m, gone, err := s.issues.DiscussionMovedTo(ctx, ref.Project.ID, int(n))
			stayed = err == nil && !gone
			if err == nil && gone && conv.CanRead(ctx, ref.Project.ID, m.ToProjectID) {
				moved, readable = m, true
			}
			return nil
		},
	)
	if errFound != nil || (d.Hidden && !mod) {
		s.notFound(w, r)
		return
	}
	if readable {
		http.Redirect(w, r, vtrabajo.DiscussionMovedHref(ref, moved.ToProject, moved.ToNumber), http.StatusPermanentRedirect)
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(n))
	cat.Name, cat.Description = categoryText(ctx, cat.Name), categoryText(ctx, cat.Description)
	sub, key := discussionSubject(ref, n), strconv.Itoa(int(n))
	vm := vbase.DiscussionVM{Ref: ref, D: d, Cat: cat, Base: base, LoggedIn: u != nil, CanModerate: mod, IsQuestion: cat.Kind == community.CatQuestion, Locked: d.Locked, Closed: d.State == "cerrada", Back: base}
	vm.Page = s.lite(w, r, ref, u, "discusiones", textos.IssuesDDiscNumero.T(ctx, int(n)), vbase.Crumb{Label: textos.IssuesDDiscTitulo.T(ctx), Href: ref.Base() + "/discusiones"}, vbase.Crumb{Label: "#" + key})
	vm.CanReply = u != nil && !d.Locked && !discussionsLocked(ref.Project) && s.can(ctx, u, authz.ProjectComment, ref)
	vm.CanManage = u != nil && !discussionsLocked(ref.Project) && (mod || (d.AuthorID != nil && *d.AuthorID == u.ID))
	vm.CanReopen = true
	vm.CloseReason = closeReasonOf(ctx, d.State, d.CloseReason)

	var cv conv.Conversation
	var relations *community.Relations
	var summary *vbase.SummaryVM
	var participants []participantes.Participant
	var reminder *vbase.ReminderVM
	var pin vbase.ChangeVM
	var errAnswer, errOriginal, errConv, errNotified, errFollowsCat, errFollowed, errExtras, errMoves, errLabels, errTransfer error
	moving := vm // loadDiscussionTransfer quita permisos: se aplica al final, sobre lo que pongan las demás
	var seen visitas.Unseen
	_ = db.Juntas(ctx,
		func(ctx context.Context) error {
			if d.AuthorID != nil {
				if a, err := s.q.GetUser(ctx, *d.AuthorID); err == nil {
					vm.AuthorAgent = a.Kind == "agent"
					if s.canSeeProfile(ctx, u, a) {
						vm.AuthorHref = "/u/" + a.Handle
					}
				}
			}
			return nil
		},
		// La conversación y lo que depende de ella.
		func(ctx context.Context) error {
			var answer *uuid.UUID
			var viewer conv.Viewer
			var reopenRefused, editRefused bool
			_ = db.Juntas(ctx,
				func(ctx context.Context) error { answer, errAnswer = s.com.AcceptedAnswer(ctx, d); return nil },
				func(ctx context.Context) error { viewer = s.viewerOf(ctx, ref, u, mod); return nil },
				func(ctx context.Context) error {
					if u != nil {
						reopenRefused = s.discussionRefusal(ctx, ref, *u, d, true) != nil
						editRefused = s.discussionRefusal(ctx, ref, *u, d, false) != nil
					}
					return nil
				},
			)
			if errAnswer != nil {
				return nil
			}
			if u != nil {
				vm.CanReopen = !reopenRefused
				viewer.FixedDescription = reopenRefused
				viewer.FixedComments = editRefused
			}
			req := convRequest(r)
			if answer != nil { // la respuesta marcada sale aunque quede en medio
				vm.AnswerID = answer.String()
				req.Keep = []uuid.UUID{*answer}
			}
			if cv, errConv = s.conv.LoadPage(ctx, sub, viewer, req); errConv != nil {
				return nil
			}
			return db.Juntas(ctx,
				func(ctx context.Context) error {
					relations = s.relaciones(ctx, ref, u, sub, cv, d.AuthorID)
					return nil
				},
				func(ctx context.Context) error { summary = s.summaryVM(ctx, ref, u, sub, base, cv); return nil },
			)
		},
		func(ctx context.Context) error {
			if vm.CloseReason == "" {
				return nil
			}
			o, visible, err := s.com.Original(ctx, ref.Project.ID, d.DuplicateOf, mod)
			if errOriginal = err; err == nil && visible {
				num := strconv.Itoa(int(o.Number))
				vm.OriginalName, vm.OriginalHref = "#"+num+" "+o.Title, ref.Base()+"/discusiones/"+num
			}
			return nil
		},
		func(ctx context.Context) error {
			if u != nil {
				vm.Sub, vm.SubWhy, errNotified = s.conv.WhyNotifiedIn(ctx, sub, u.ID, idioma.Actual(ctx))
			}
			return nil
		},
		func(ctx context.Context) error {
			if u != nil {
				vm.FollowsCat, errFollowsCat = s.conv.FollowsCategory(ctx, cat.ID, u.ID)
			}
			return nil
		},
		func(ctx context.Context) error {
			if u != nil {
				vm.Saved = s.savedLater(ctx, ref, u, conv.SavedDiscussion, key)
			}
			return nil
		},
		func(ctx context.Context) error {
			if u != nil {
				vm.FollowsLabels, errFollowed = s.conv.FollowedLabels(ctx, ref.Project.ID, u.ID)
			}
			return nil
		},
		func(ctx context.Context) error { s.pinned(ctx, ref, u, sub, &pin, base); return nil },
		func(ctx context.Context) error { participants = s.participants(ctx, sub); return nil },
		func(ctx context.Context) error { reminder = s.reminderVM(ctx, ref, u, sub, base); return nil },
		func(ctx context.Context) error { errExtras = s.loadDiscussionExtras(ctx, &vm, u); return nil },
		func(ctx context.Context) error { errMoves = s.loadDiscussionMoves(ctx, &vm); return nil },
		func(ctx context.Context) error { s.loadDiscussionRelease(r.WithContext(ctx), &vm, u); return nil },
		func(ctx context.Context) error {
			errTransfer = s.loadDiscussionTransfer(ctx, &moving, u, stayed)
			return nil
		},
		// Las que escriben (etiquetas de fábrica, la visita), las últimas: escribir olvida los permisos leídos en la petición, y así
		// las de arriba ya los preguntaron.
		func(ctx context.Context) error { errLabels = s.loadDiscussionLabels(ctx, &vm, u); return nil },
		func(ctx context.Context) error { seen = s.visitNow(ctx, u, sub); return nil },
	)
	// Gana el primer fallo en el orden en que se leía la página.
	for _, step := range []struct {
		err error
		say idioma.Texto
	}{{errAnswer, textos.IssuesDDiscNoLeerRespuesta}, {errOriginal, textos.IssuesDDiscNoLeerOriginal},
		{errConv, textos.IssuesDDiscNoLeerConversacion}, {errNotified, textos.IssuesDDiscNoLeerAvisos},
		{errFollowsCat, textos.IssuesDDiscNoLeerAvisos}, {errFollowed, textos.IssuesDDiscNoLeerAvisos},
		{errExtras, textos.IssuesDDiscNoLeerVotos}, {errMoves, textos.IssuesDDiscNoLeerCategorias},
		{errLabels, textos.IssuesDDiscNoLeerEtiquetas}, {errTransfer, textos.IssuesDDiscNoLeerTraslado}} {
		if step.err != nil {
			s.fail(w, r, http.StatusInternalServerError, step.say.T(ctx), step.err.Error())
			return
		}
	}
	vm.Transfer, vm.Targets = moving.Transfer, moving.Targets
	if moving.Transfer.To != nil { // el original ya no se cierra, reabre ni convierte
		vm.CanManage, vm.CanConvert = false, false
	}
	vm.DescHTML, vm.DescRaw = cv.Description.HTML, cv.Description.Raw
	raw := vm.DescRaw
	if cv.Description.Hidden != nil { // lo oculto por moderación no sale en la tarjeta
		raw = ""
	}
	desc := shareText(raw, textos.IssuesDDiscMetaUna.T(ctx, int(n), cat.Name, ui.FullName(ref.Org.Slug, ref.Project.Slug)))
	if !d.Hidden {
		vm.Meta = s.metaProject(ctx, ref, u, "article", d.Title+" · "+ui.FullName(ref.Org.Slug, ref.Project.Slug), desc, base)
	}
	vm.CV = vbase.ChangeVM{Page: vm.Page, Base: base, X: vbase.ChangeConv{Conv: cv, CanComment: vm.CanReply, Emojis: conv.Emojis}}
	vm.CV.X.Relaciones = relations
	vm.CV.AgentSummary = summary
	vm.CV.CanPin, vm.CV.Pinned = pin.CanPin, pin.Pinned
	vm.CV.Participants, vm.CV.Reminder = participants, reminder
	// Calcula en la memoria compartida (memo): fuera de Juntas.
	if u != nil && d.AuthorID != nil && *d.AuthorID == u.ID {
		vm.Welcome = s.welcomeFor(ctx, ref, u, "discussion", key, true)
	}
	vm.CV.Unseen = markUnseen(seen, &vm.CV.X.Conv)
	s.render(w, r, http.StatusOK, vtrabajo.DiscussionView_(vm))
}

// ---------- escribir ----------

func (s *Server) discussionOf(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) (store.Discussion, store.DiscussionCategory, bool) {
	n, ok := parseNumber(r)
	if !ok || !ref.Project.DiscussionsOn {
		s.notFound(w, r)
		return store.Discussion{}, store.DiscussionCategory{}, false
	}
	d, cat, err := s.com.DiscussionByNumber(r.Context(), ref.Project.ID, n)
	if err != nil || (d.Hidden && !s.canModerate(r.Context(), &u, ref)) {
		s.notFound(w, r)
		return d, cat, false
	}
	return d, cat, true
}

func (s *Server) discussionComment(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	d, _, ok := s.discussionOf(w, r, ref, u)
	if !ok {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	if d.Locked {
		s.finish(w, r, base, errString(textos.IssuesDDiscYaNoRespuestas.T(ctx)), "")
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	ci := conv.CommentInput{Body: r.PostFormValue("body")}
	if t := r.PostFormValue("thread"); t != "" {
		id, err := uuid.Parse(t)
		if err != nil {
			s.finish(w, r, base, errString(textos.IssuesDDiscHiloNoExiste.T(ctx)), "")
			return
		}
		ci.ThreadID = &id
	}
	c, err := s.conv.AddComment(ctx, discussionSubject(ref, d.Number), convActor(u), ci)
	if err != nil {
		switch err {
		case conv.ErrEmpty, conv.ErrTooLong, conv.ErrBadThread:
			s.finish(w, r, base, errString(idioma.Mensaje(ctx, err)), "")
		default:
			s.finish(w, r, base, err, "")
		}
		return
	}
	_ = s.q.TouchDiscussion(ctx, store.TouchDiscussionParams{ProjectID: d.ProjectID, Number: d.Number})
	http.Redirect(w, r, base+"#c-"+c.ID.String(), http.StatusSeeOther)
}

func (s *Server) discussionState(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	d, _, ok := s.discussionOf(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	mod := s.canModerate(ctx, &u, ref)
	own := d.AuthorID != nil && *d.AuthorID == u.ID
	var err error
	msg := ""
	switch act := r.PostFormValue("accion"); act {
	case "cerrar", "reabrir":
		if !mod && !own {
			s.fail(w, r, http.StatusForbidden, textos.IssuesDDiscSoloAbrioOModera.T(ctx), "")
			return
		}
		state := "cerrada"
		msg = textos.IssuesDDiscFlashCerrada.T(ctx)
		var author *uuid.UUID // quien la abrió, sin moderar ni triaje: la sentencia vuelve a mirar quién la cerró
		if act == "reabrir" && !mod && !s.can(ctx, &u, authz.ProjectLand, ref) {
			if why := s.discussionRefusal(ctx, ref, u, d, true); why != nil {
				s.refuseIssueText(w, r, ref, why)
				return
			}
			author = &u.ID
		}
		if author != nil && d.State != "abierta" { // reabrir lo propio ocupa sitio en el tope de abiertas
			if rerr := s.com.ReopenRoom(ctx, ref.Project, u); rerr != nil {
				if !s.overLimit(w, r, rerr) {
					s.finish(w, r, base, rerr, "")
				}
				return
			}
		}
		if act == "reabrir" && d.ConvertedIssue != nil {
			s.finish(w, r, base, errString(textos.IssuesDDiscFlashEsIssue.T(ctx)), "")
			return
		}
		var reason *string
		var original *int32
		if act == "reabrir" {
			state, msg = "abierta", textos.IssuesDDiscFlashReabierta.T(ctx)
		} else {
			of := 0
			if v := issues.ParseNumbers([]string{r.PostFormValue("duplicada_de")}); len(v) > 0 {
				of = v[0]
			}
			var cerr error
			if reason, original, cerr = s.com.CheckCloseReason(ctx, d, closeReasonCode(r.PostFormValue("motivo")), of, mod); cerr != nil {
				s.finish(w, r, base, comErr(cerr), "")
				return
			}
		}
		var changed int64
		changed, err = s.q.SetDiscussionState(ctx, store.SetDiscussionStateParams{ProjectID: d.ProjectID, Number: d.Number, State: state, By: u.ID, Author: author, Reason: reason, DuplicateOf: original})
		if err == nil && changed == 0 && author != nil {
			s.refuseIssueText(w, r, ref, errDiscussionClosed)
			return
		}
	case "bloquear", "desbloquear", "fijar", "desfijar", "ocultar", "mostrar":
		if !mod {
			s.fail(w, r, http.StatusForbidden, textos.IssuesDDiscSoloModera.T(ctx), "")
			return
		}
		if act == "ocultar" {
			issue, titleStays, herr := s.hideDiscussion(ctx, d, u, "fuera-de-tema", s.hideRecorder(r, &ref.Org.ID, u, nil))
			msg = textos.IssuesDDiscFlashOculta.T(ctx)
			switch {
			case herr != nil && issue != "":
				s.logErr(r, herr)
				err = errString(textos.IssuesDDiscOcultaSinIssue.T(ctx, issue))
			case herr != nil:
				err = herr
			case titleStays != "":
				s.avisoSet(w, "aviso", msg+textos.IssuesDDiscOcultaConTitulo.T(ctx, issue, titleStays))
				msg = ""
			case issue != "":
				msg += textos.IssuesDDiscOcultaConDescripcion.T(ctx, issue)
			}
			break
		}
		switch act {
		case "bloquear":
			msg = textos.IssuesDDiscFlashBloqueada.T(ctx)
			err = s.q.SetDiscussionLocked(ctx, store.SetDiscussionLockedParams{ProjectID: d.ProjectID, Number: d.Number, Locked: true})
		case "desbloquear":
			msg = textos.IssuesDDiscFlashDesbloqueada.T(ctx)
			err = s.q.SetDiscussionLocked(ctx, store.SetDiscussionLockedParams{ProjectID: d.ProjectID, Number: d.Number, Locked: false})
		case "fijar":
			msg = textos.IssuesDDiscFlashFijada.T(ctx)
			var pinned int64 // cero: está oculta, quizá desde hace un instante
			pinned, err = s.q.SetDiscussionPinned(ctx, store.SetDiscussionPinnedParams{ProjectID: d.ProjectID, Number: d.Number, Pinned: true})
			if err == nil && pinned == 0 {
				err = errString(textos.IssuesDDiscOcultaNoSeFija.T(ctx))
			}
		case "desfijar":
			msg = textos.IssuesDDiscFlashDesfijada.T(ctx)
			_, err = s.q.SetDiscussionPinned(ctx, store.SetDiscussionPinnedParams{ProjectID: d.ProjectID, Number: d.Number, Pinned: false})
		case "mostrar":
			ok, rerr := s.canShowDiscussion(ctx, ref, d, u.ID)
			if rerr != nil {
				s.finish(w, r, base, rerr, "")
				return
			}
			if !ok {
				s.fail(w, r, http.StatusForbidden, textos.IssuesDDiscNoRestauras.T(ctx), textos.IssuesDDiscOcultoOtro.T(ctx))
				return
			}
			msg = textos.IssuesDDiscFlashVisible.T(ctx)
			if d.ConvertedIssue != nil {
				msg += textos.IssuesDDiscRestauraIssue.T(ctx, int(*d.ConvertedIssue))
			}
			if d.Hidden { // si se leyó a la vista no hay nada que restaurar, ni se comprobó quién la ocultó
				err = s.q.ShowDiscussion(ctx, store.ShowDiscussionParams{ProjectID: d.ProjectID, Number: d.Number})
			}
		}
	default:
		s.notFound(w, r)
		return
	}
	if err == nil {
		s.auditDiscussionState(r, ref, u, d, r.PostFormValue("accion"))
		s.announceDiscussionState(ctx, ref, u, d, r.PostFormValue("accion"))
	}
	s.finish(w, r, base, err, msg)
}

func (s *Server) discussionAnswer(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	d, cat, ok := s.discussionOf(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	if cat.Kind != community.CatQuestion {
		s.finish(w, r, base, errString(textos.IssuesDDiscSoloPreguntas.T(ctx)), "")
		return
	}
	if !(s.canModerate(ctx, &u, ref) || (d.AuthorID != nil && *d.AuthorID == u.ID)) {
		s.fail(w, r, http.StatusForbidden, textos.IssuesDDiscSoloPregunto.T(ctx), "")
		return
	}
	var answer *uuid.UUID
	if r.PostFormValue("quitar") == "" {
		id, err := uuid.Parse(r.PostFormValue("comentario"))
		valid := false
		if err == nil {
			if valid, err = s.com.AnswerVisible(ctx, d, id); err != nil {
				s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoComprobarRespuesta.T(ctx), err.Error())
				return
			}
		}
		if !valid {
			s.finish(w, r, base, errString(textos.IssuesDDiscRespuestaDirecta.T(ctx)), "")
			return
		}
		answer = &id
	}
	err := s.q.SetDiscussionAnswer(ctx, store.SetDiscussionAnswerParams{ProjectID: d.ProjectID, Number: d.Number, AnswerCommentID: answer})
	if event := community.AnswerEvent(d.AnswerCommentID, answer); err == nil && event != "" {
		var data map[string]any
		if answer != nil {
			data = map[string]any{"comment_id": answer.String()}
		}
		if werr := s.conv.RecordEvent(ctx, discussionSubject(ref, d.Number), convActor(u), event, data); werr != nil {
			slog.WarnContext(ctx, "la respuesta marcada quedó sin entrada en la línea de tiempo", "número", d.Number, "error", werr)
		}
		if event == community.EventAnswerMarked && !d.Hidden {
			if werr := s.conv.NotifyAnswerAccepted(ctx, discussionSubject(ref, d.Number), convActor(u), *answer); werr != nil {
				slog.WarnContext(ctx, "no se pudo avisar a quien respondió", "número", d.Number, "error", werr)
			}
		}
		if d.AuthorID == nil || *d.AuthorID != u.ID {
			s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "discussion.answer", ResourceKind: "discussion", ResourceID: discussionReportID(ref, d.Number), IP: clientIP(r),
				Detail: map[string]any{"marcada": answer != nil}}.By(authz.ActorOf(u)))
		}
	}
	msg := textos.IssuesDDiscFlashMarcada.T(ctx)
	if answer == nil {
		msg = textos.IssuesDDiscFlashDesmarcada.T(ctx)
	}
	s.finish(w, r, base, err, msg)
}

// ---------- reportar ----------

func discussionReportID(ref vbase.ProjectRef, n int32) string {
	return ref.Project.ID.String() + ":" + strconv.Itoa(int(n))
}

func (s *Server) reportDiscussionForm(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	d, _, ok := s.discussionOf(w, r, ref, *u)
	if !ok {
		return
	}
	pg := s.lite(w, r, ref, u, "discusiones", textos.IssuesDDiscReportar.T(r.Context()), vbase.Crumb{Label: textos.IssuesDDiscTitulo.T(r.Context()), Href: ref.Base() + "/discusiones"}, vbase.Crumb{Label: textos.IssuesDDiscReportar.T(r.Context())})
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	s.reportForm(w, r, pg, textos.IssuesDDiscLaDiscusion.T(r.Context(), d.Title), base+"/reportar", base, s.reportGoesTo(r.Context(), ref, d.AuthorID))
}

func (s *Server) reportDiscussionPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	d, _, ok := s.discussionOf(w, r, ref, *u)
	if !ok {
		return
	}
	reason, detail, ok := s.readReport(w, r)
	if !ok {
		s.fail(w, r, http.StatusBadRequest, textos.IssuesDDiscFormMal.T(r.Context()), textos.IssuesDDiscRecarga.T(r.Context()))
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	_, err := s.com.Report(r.Context(), community.ReportInput{Reporter: *u, Kind: "discussion", TargetID: discussionReportID(ref, d.Number), Label: "Discusión #" + strconv.Itoa(int(d.Number)) + ": " + d.Title,
		Href: base, TargetUser: d.AuthorID, Project: &ref.Project.ID, Reason: reason, Detail: detail})
	s.reportDone(w, r, base, err)
}

// canShowDiscussion dice si by puede restaurar d: quien escribió en ella no restaura lo que ocultó otra persona (conv.ErrOwnRestore).
func (s *Server) canShowDiscussion(ctx context.Context, ref vbase.ProjectRef, d store.Discussion, by uuid.UUID) (bool, error) {
	wrote := func(id uuid.UUID) (bool, error) {
		if d.AuthorID != nil && *d.AuthorID == id {
			return true, nil
		}
		return s.conv.WroteIn(ctx, discussionSubject(ref, d.Number), id)
	}
	if !d.Hidden || d.HiddenBy != nil && *d.HiddenBy == by {
		return true, nil
	}
	mine, err := wrote(by)
	if err != nil || !mine {
		return !mine, err
	}
	if d.HiddenBy == nil {
		return false, nil
	}
	return wrote(*d.HiddenBy)
}
