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
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
	"jighub/internal/web/ui"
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

func discussionSubject(ref ProjectRef, n int32) conv.Subject {
	return conv.Subject{Project: convProject(ref), Kind: "discussion", Key: strconv.Itoa(int(n))}
}

func parseNumber(r *http.Request) (int32, bool) {
	n, err := strconv.Atoi(r.PathValue("n"))
	return int32(n), err == nil && n > 0
}

// ---------- lista ----------

// CatVM es una categoría de discusiones.
type CatVM struct {
	Slug, Name, Help, Kind string
}

// DiscRow es una discusión en la lista.
type DiscRow struct {
	Number      int32
	Title       string
	Href        string
	Category    string
	Author      string
	AuthorAgent bool
	AuthorID    *uuid.UUID // la cuenta que la abrió, si se sabe
	Comments    int
	Answered    bool
	Closed      bool
	Locked      bool
	Pinned      bool
	Hidden      bool
	Question    bool
	Votes       int
	Poll        bool
	Issue       int // número del issue en que se convirtió; 0 si no
	At          time.Time
	Labels      []labels.Label
	Reason      string // motivo de cierre como se lee; "" abierta o sin motivo
	Snippet     string // al buscar: el trozo del texto o de una respuesta que coincide
	Unseen      int    // comentarios nuevos desde tu última visita
}

// closeReasons son los motivos de cierre como van en los formularios y en la dirección, en el orden en que se ofrecen.
var closeReasons = []struct{ Slug, Code string }{
	{"resuelta", community.CloseResolved},
	{"desactualizada", community.CloseOutdated},
	{"duplicada", community.CloseDuplicate},
}

// closeReasonCode traduce el `motivo` escrito; uno que no conoce pasa tal cual y lo rechaza la comprobación.
func closeReasonCode(slug string) string {
	for _, m := range closeReasons {
		if m.Slug == slug {
			return m.Code
		}
	}
	return slug
}

// closeReasonOf es el motivo como se lee de una discusión cerrada; "" si sigue abierta o se cerró sin motivo.
func closeReasonOf(state string, reason *string) string {
	if state != "cerrada" || reason == nil {
		return ""
	}
	return community.CloseReasonLabel(*reason)
}

// DiscussionsVM es la lista de discusiones de un proyecto.
type DiscussionsVM struct {
	Page
	Ref         ProjectRef
	Cats        []CatVM
	Active      string
	State       string
	Text        string
	Rows        []DiscRow
	Total       int
	Prev, Next  string
	LoggedIn    bool
	CanModerate bool
	CanSettings bool
	HasUnseen   bool          // alguna discusión ya visitada tiene comentarios nuevos
	Sort        string        // "" (recientes) o "votos"
	FeedHref    string        // feed Atom; solo proyectos públicos
	AgentFilter AgentFilterVM // chip «Ocultar agentes»: oculta las discusiones de autores agentes (agentes_filtro.go)
	Label       string        // etiqueta por la que se filtra; "" todas
	AllLabels   []labels.Label
	Reason      string // motivo de cierre por el que se filtra, como va en la dirección; "" todos
	Answer      string // «sin» o «con» respuesta aceptada (solo preguntas); "" todas
	Questions   bool   // el proyecto tiene alguna categoría de preguntas
	Author      string // solo las que abrió esa cuenta; "" todas
	Me          string // quien mira, para «Mías»; "" sin sesión
	FollowsCat  bool   // quien mira sigue la categoría activa (discusiones_temas.go)
	FollowsTag  bool   // y la etiqueta por la que filtra
	Problem     string // por qué no se pudo buscar con lo escrito (discusiones_filtros.go)
	Saved       SavedSearchesVM
}

// withLabel es la misma lista filtrando por la etiqueta name ("" la quita), para armar sus enlaces.
func (vm DiscussionsVM) withLabel(name string) DiscussionsVM {
	vm.Label = name
	return vm
}

const discPageSize = 25

func (s *Server) discussionList(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	vm := DiscussionsVM{Ref: ref, LoggedIn: u != nil, Active: r.URL.Query().Get("categoria"), State: r.URL.Query().Get("estado"), Text: strings.TrimSpace(r.URL.Query().Get("q")), Sort: r.URL.Query().Get("orden"), AgentFilter: agentFilterOf(r)}
	if utf8.RuneCountInString(vm.Text) > orgAllDiscText { // el mismo largo que en la lista de la organización
		vm.Text = string([]rune(vm.Text)[:orgAllDiscText])
	}
	vm.Page = s.lite(w, r, ref, u, "discusiones", "Discusiones", Crumb{Label: "Discusiones"})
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las categorías", err.Error())
		return
	}
	known := map[string]bool{}
	for _, c := range cats {
		known[c.Slug] = true
		vm.Questions = vm.Questions || c.Kind == community.CatQuestion
		if c.Archived && c.Slug != vm.Active { // una archivada solo sale en la barra mientras se mira
			continue
		}
		vm.Cats = append(vm.Cats, CatVM{Slug: c.Slug, Name: c.Name, Help: c.Description, Kind: c.Kind})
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
				s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus avisos", err.Error())
				return
			}
		}
	}
	if vm.AllLabels, err = s.labels.Effective(ctx, convProject(ref)); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las etiquetas", err.Error())
		return
	}
	if name := strings.TrimSpace(r.URL.Query().Get("etiqueta")); name != "" {
		vm.Label = currentLabelName(vm.AllLabels, name)
	}
	if u != nil && vm.Label != "" {
		followed, err := s.conv.FollowedLabels(ctx, ref.Project.ID, u.ID)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus avisos", err.Error())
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
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las discusiones", err.Error())
			return
		}
		total, _ := s.q.CountDiscussions(ctx, store.CountDiscussionsParams{ProjectID: ref.Project.ID, Category: vm.Active, State: vm.State, ShowHidden: vm.CanModerate, Query: likeEscapeWeb(vm.Text), HideAgents: vm.AgentFilter.On, Label: vm.Label, Reason: reason, Answered: answered, Author: vm.Author})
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
	counts, _ := s.conv.Counts(ctx, convProject(ref), "discussion", keys)
	applied, err := s.labels.ForSubjects(ctx, convProject(ref), "discussion", keys)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las etiquetas", err.Error())
		return
	}
	for i, d := range rows {
		vm.Rows = append(vm.Rows, DiscRow{Number: d.Number, Title: d.Title, Href: ref.Base() + "/discusiones/" + keys[i], Category: d.CategoryName, Author: d.AuthorName, AuthorAgent: s.esAgente(ctx, d.AuthorName), AuthorID: d.AuthorID,
			Comments: counts[keys[i]], Answered: d.Answered, Closed: d.State == "cerrada", Locked: d.Locked, Pinned: d.Pinned, Hidden: d.Hidden,
			Question: d.CategoryKind == community.CatQuestion, Votes: int(d.Votes), Poll: d.Poll, At: d.LastActivityAt.Time, Labels: applied[keys[i]],
			Reason: closeReasonOf(d.State, d.CloseReason), Snippet: d.Snippet})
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
			q = append(q, agentsParam+"="+agentsHide)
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
		vm.Meta = s.metaProject(ref, u, "website", "Discusiones de "+full, "Preguntas, ideas y anuncios de "+full+", en jighub.", pathq)
	}
	s.render(w, r, http.StatusOK, discussionListView(vm))
}

// likeEscapeWeb evita que % y _ del texto escrito funcionen como comodines en ILIKE.
func likeEscapeWeb(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// ---------- nueva ----------

// DiscussionFormVM es el formulario de una discusión nueva.
type DiscussionFormVM struct {
	Page
	Ref      ProjectRef
	Cats     []CatVM
	Selected string
	Title    string
	Body     string
	Options  string // opciones de la encuesta, una por línea
	Closes   string // fecha de cierre de la encuesta, como la manda el campo
	Multiple bool   // la encuesta admite varias respuestas
	Alert    string // por qué no se abrió
	// Plantillas por categoría (discusiones_plantillas.go).
	Templates       []community.DiscussionTemplate
	TemplatePath    string           // de dónde viene el texto, si es una plantilla sin tocar
	TemplateNotice  string           // por qué no se cambió el texto
	TemplateOffered string           // la plantilla de la categoría, cuando el texto ya tenía otra cosa
	Warnings        []issues.Warning // plantillas que no valen; solo para quien modera
	Welcome         *Welcome         // saludo del proyecto a quien todavía no escribió aquí (saludo.go)
}

func (s *Server) discussionNew(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !ref.Project.DiscussionsOn || discussionsLocked(ref.Project) || !s.can(ctx, u, authz.ProjectComment, ref) {
		s.fail(w, r, http.StatusForbidden, "No puedes abrir discusiones aquí", "El proyecto las tiene apagadas o en solo lectura, o tu rol no permite participar.")
		return
	}
	vm := s.discussionFormVM(w, r, ref, u, r.URL.Query().Get("categoria"))
	// Lo que llega escrito en la dirección («Abrir discusión» desde unas líneas); abrirla sigue pidiendo enviar el formulario.
	q := r.URL.Query()
	vm.Title, vm.Body = q.Get("titulo"), q.Get("cuerpo")
	vm.preloadTemplate()
	s.render(w, r, http.StatusOK, discussionFormView(vm))
}

// discussionFormVM arma el formulario vacío con la categoría pedida o, si no se ofrece, «general» (o la primera, que es la que
// enseña el navegador).
func (s *Server) discussionFormVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, asked string) DiscussionFormVM {
	ctx := r.Context()
	cats, _ := s.com.Categories(ctx, ref.Project.ID)
	mod := s.canModerate(ctx, u, ref)
	vm := DiscussionFormVM{Ref: ref}
	for _, c := range cats {
		if (c.Kind == community.CatAnnouncement && !mod) || c.Archived {
			continue
		}
		vm.Cats = append(vm.Cats, CatVM{Slug: c.Slug, Name: c.Name, Help: c.Description, Kind: c.Kind})
	}
	offered := func(slug string) bool {
		return slices.ContainsFunc(vm.Cats, func(c CatVM) bool { return c.Slug == slug })
	}
	switch {
	case offered(asked):
		vm.Selected = asked
	case offered("general"):
		vm.Selected = "general"
	case len(vm.Cats) > 0:
		vm.Selected = vm.Cats[0].Slug
	}
	templates := s.discussionTemplates(ctx, ref)
	vm.Templates = templates.list
	if mod {
		vm.Warnings = slices.Clone(templates.warnings)
		for _, t := range templates.list {
			if !slices.ContainsFunc(cats, func(c store.DiscussionCategory) bool { return c.Slug == t.Category }) {
				vm.Warnings = append(vm.Warnings, issues.Warning{Source: t.Path, Problems: []string{"no hay ninguna categoría «" + t.Category + "»: el archivo se llama como la dirección de la categoría"}})
			}
		}
	}
	vm.Welcome = s.welcomeFor(ctx, ref, u, "", "", false)
	vm.Page = s.lite(w, r, ref, u, "discusiones", "Nueva discusión", Crumb{Label: "Discusiones", Href: ref.Base() + "/discusiones"}, Crumb{Label: "Nueva"})
	return vm
}

func (s *Server) discussionCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
		vm.typed(r)
		vm.useTemplate()
		s.render(w, r, http.StatusOK, discussionFormView(vm))
		return
	}
	body := strings.TrimSpace(r.PostFormValue("texto"))
	if body == "" {
		s.discussionFormFail(w, r, ref, u, errString("Escribe de qué quieres hablar: una discusión sin texto no se abre."))
		return
	}
	if len(body) > conv.MaxBody { // antes de abrirla: si no, quedaría una discusión sin texto
		s.discussionFormFail(w, r, ref, u, errString(conv.ErrTooLong.Error()))
		return
	}
	if err := conv.CheckText(ctx, body); err != nil { // antes de abrirla: quedaría sin texto
		s.discussionFormFail(w, r, ref, u, err)
		return
	}
	d, err := s.com.OpenDiscussion(ctx, community.NewDiscussion{Project: ref.Project, Author: u, Category: formVal(r, "categoria"), Title: r.PostFormValue("titulo"), IsMaintainer: s.canModerate(ctx, &u, ref), PollOptions: strings.Split(r.PostFormValue("opciones"), "\n"), PollCloses: r.PostFormValue("cierra"), PollMultiple: r.PostFormValue("varias") != "", BodyBytes: len(body), Body: body})
	if conv.IsHeld(err) { // primeras.go: espera a que la aprueben
		s.answerHeld(w, r, err)
		return
	}
	if err != nil {
		s.discussionFormFail(w, r, ref, u, comErr(err))
		return
	}
	// Quien la abre la sigue.
	if err := s.conv.AutoSubscribe(ctx, discussionSubject(ref, d.Number), u.ID, conv.ReasonAuthor); err != nil {
		slog.WarnContext(ctx, "quien abrió la discusión no quedó siguiéndola", "número", d.Number, "error", err)
	}
	if err := s.conv.SetDescription(conv.Charged(ctx), discussionSubject(ref, d.Number), convActor(u), body); err != nil {
		slog.ErrorContext(ctx, "la discusión se abrió sin texto", "número", d.Number, "error", err)
		s.finish(w, r, ref.Base()+"/discusiones/"+strconv.Itoa(int(d.Number)),
			errString("La discusión #"+strconv.Itoa(int(d.Number))+" se abrió, pero su texto no se guardó. No la abras otra vez: copia tu texto y ponlo en ella."), "")
		return
	}
	s.conv.Announce(ctx, discussionSubject(ref, d.Number), convActor(u), conv.OccurredDiscussionOpened)
	http.Redirect(w, r, ref.Base()+"/discusiones/"+strconv.Itoa(int(d.Number)), http.StatusSeeOther)
}

// ---------- ver ----------

// DiscussionVM es una discusión con su conversación.
type DiscussionVM struct {
	Page
	Ref         ProjectRef
	D           store.Discussion
	Cat         store.DiscussionCategory
	CV          ChangeVM // lo que reutilizan las piezas de conversación (hilos, comentarios, reacciones)
	DescHTML    string
	DescRaw     string
	AuthorHref  string
	AuthorAgent bool
	Base        string
	AnswerID    string
	IsQuestion  bool
	LoggedIn    bool
	CanReply    bool
	CanManage   bool // autor o quien modera: cerrar y marcar respuesta
	CanModerate bool
	Locked      bool
	Closed      bool
	Back        string
	// Discusiones avanzadas (discusiones_avanzadas.go).
	Votes         int
	Voted         bool
	CanVote       bool
	VoteCounts    map[string]int
	VoteMine      map[string]bool
	Poll          *PollVM
	Converted     int // número del issue en que se convirtió; 0 si no
	ConvertedHref string
	CanConvert    bool
	CanReopen     bool   // false: bloqueada, o la cerró otra persona (D36)
	Sub           string // conv.SubSubscribed, conv.SubMuted o "" (discusiones_seguir.go)
	SubWhy        []string
	FollowsCat    bool // sigue las discusiones nuevas de su categoría (discusiones_temas.go)
	FollowsLabels map[uuid.UUID]bool
	Saved         bool // quien mira la tiene guardada para después (para_despues.go)
	// Etiquetas (discusiones_etiquetas.go).
	Labels    []labels.Label // puestas a esta discusión
	Available []labels.Label // las que se pueden poner todavía
	CanLabel  bool
	// Cambiar de categoría y el issue del que salió (convertir_discusion.go).
	FromIssue     int
	FromIssueHref string // vacío si los issues están apagados
	MoveTo        []CatVM
	// La versión que anuncia (versiones_discusion.go); vacíos si no anuncia ninguna que quien mira pueda ver.
	ReleaseTag, ReleaseHref string
	CloseReason             string // motivo de cierre como se lee; "" abierta o sin motivo
	// La original de una duplicada; vacíos si quien mira no la puede ver.
	OriginalName, OriginalHref string
	// Traslado a otro proyecto (discusiones_trasladar.go).
	Transfer issues.TransferInfo
	Targets  []TransferTarget
	Welcome  *Welcome // solo para quien abrió esta, si es lo primero suyo (saludo.go)
}

func (s *Server) discussionView(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	n, ok := parseNumber(r)
	if !ok || !ref.Project.DiscussionsOn {
		s.notFound(w, r)
		return
	}
	d, cat, err := s.com.DiscussionByNumber(ctx, ref.Project.ID, n)
	mod := s.canModerate(ctx, u, ref)
	if err != nil || (d.Hidden && !mod) {
		s.notFound(w, r)
		return
	}
	if s.redirectMovedDiscussion(w, r, ref, n) {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(n))
	vm := DiscussionVM{Ref: ref, D: d, Cat: cat, Base: base, LoggedIn: u != nil, CanModerate: mod, IsQuestion: cat.Kind == community.CatQuestion, Locked: d.Locked, Closed: d.State == "cerrada", Back: base}
	vm.Page = s.lite(w, r, ref, u, "discusiones", "Discusión "+strconv.Itoa(int(n)), Crumb{Label: "Discusiones", Href: ref.Base() + "/discusiones"}, Crumb{Label: "#" + strconv.Itoa(int(n))})
	vm.CanReply = u != nil && !d.Locked && !discussionsLocked(ref.Project) && s.can(ctx, u, authz.ProjectComment, ref)
	vm.CanManage = u != nil && !discussionsLocked(ref.Project) && (mod || (d.AuthorID != nil && *d.AuthorID == u.ID))
	if d.AuthorID != nil {
		if a, err := s.q.GetUser(ctx, *d.AuthorID); err == nil {
			vm.AuthorAgent = a.Kind == "agent"
			if s.canSeeProfile(ctx, u, a) {
				vm.AuthorHref = "/u/" + a.Handle
			}
		}
	}
	answer, err := s.com.AcceptedAnswer(ctx, d)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la respuesta marcada", err.Error())
		return
	}
	if answer != nil {
		vm.AnswerID = answer.String()
	}
	if vm.CloseReason = closeReasonOf(d.State, d.CloseReason); vm.CloseReason != "" {
		original, visible, err := s.com.Original(ctx, ref.Project.ID, d.DuplicateOf, mod)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la discusión original", err.Error())
			return
		}
		if visible {
			num := strconv.Itoa(int(original.Number))
			vm.OriginalName, vm.OriginalHref = "#"+num+" "+original.Title, ref.Base()+"/discusiones/"+num
		}
	}
	viewer := s.viewerOf(ctx, ref, u, mod)
	vm.CanReopen = true
	if u != nil {
		vm.CanReopen = s.discussionRefusal(ctx, ref, *u, d, true) == nil
		viewer.FixedDescription = !vm.CanReopen
		viewer.FixedComments = s.discussionRefusal(ctx, ref, *u, d, false) != nil
	}
	req := convRequest(r)
	if answer != nil { // la respuesta marcada sale aunque quede en medio
		req.Keep = []uuid.UUID{*answer}
	}
	cv, err := s.conv.LoadPage(ctx, discussionSubject(ref, n), viewer, req)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la conversación", err.Error())
		return
	}
	if u != nil {
		if vm.Sub, vm.SubWhy, err = s.conv.WhyNotified(ctx, discussionSubject(ref, n), u.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus avisos", err.Error())
			return
		}
		if vm.FollowsCat, err = s.conv.FollowsCategory(ctx, cat.ID, u.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus avisos", err.Error())
			return
		}
		vm.Saved = s.savedLater(ctx, ref, u, conv.SavedDiscussion, strconv.Itoa(int(n)))
		if vm.FollowsLabels, err = s.conv.FollowedLabels(ctx, ref.Project.ID, u.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer tus avisos", err.Error())
			return
		}
	}
	vm.DescHTML, vm.DescRaw = cv.Description.HTML, cv.Description.Raw
	raw := vm.DescRaw
	if cv.Description.Hidden != nil { // lo oculto por moderación no sale en la tarjeta
		raw = ""
	}
	desc := shareText(raw, "Discusión "+strconv.Itoa(int(n))+" en "+cat.Name+" de "+ui.FullName(ref.Org.Slug, ref.Project.Slug)+".")
	if !d.Hidden {
		vm.Meta = s.metaProject(ref, u, "article", d.Title+" · "+ui.FullName(ref.Org.Slug, ref.Project.Slug), desc, base)
	}
	vm.CV = ChangeVM{Page: vm.Page, Base: base, X: ChangeConv{Conv: cv, CanComment: vm.CanReply, Emojis: conv.Emojis}}
	vm.CV.X.Relaciones = s.relaciones(ctx, ref, u, discussionSubject(ref, n), cv, d.AuthorID)
	if u != nil && d.AuthorID != nil && *d.AuthorID == u.ID {
		vm.Welcome = s.welcomeFor(ctx, ref, u, "discussion", strconv.Itoa(int(n)), true)
	}
	vm.CV.AgentSummary = s.summaryVM(ctx, ref, u, discussionSubject(ref, n), base, cv)
	vm.CV.Unseen = s.visit(ctx, u, discussionSubject(ref, n), &vm.CV.X.Conv)
	s.pinned(ctx, ref, u, discussionSubject(ref, n), &vm.CV, base)
	vm.CV.Participants = s.participants(ctx, discussionSubject(ref, n))
	vm.CV.Reminder = s.reminderVM(ctx, ref, u, discussionSubject(ref, n), base)
	if err := s.loadDiscussionExtras(ctx, &vm, u); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los votos", err.Error())
		return
	}
	if err := s.loadDiscussionMoves(ctx, &vm); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las categorías", err.Error())
		return
	}
	if err := s.loadDiscussionLabels(ctx, &vm, u); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las etiquetas", err.Error())
		return
	}
	s.loadDiscussionRelease(r, &vm, u)
	if err := s.loadDiscussionTransfer(ctx, &vm, u); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el traslado", err.Error())
		return
	}
	s.render(w, r, http.StatusOK, discussionView_(vm))
}

// ---------- escribir ----------

func (s *Server) discussionOf(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) (store.Discussion, store.DiscussionCategory, bool) {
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

func (s *Server) discussionComment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	d, _, ok := s.discussionOf(w, r, ref, u)
	if !ok {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	if d.Locked {
		s.finish(w, r, base, errString("Esta discusión está bloqueada: ya no admite respuestas."), "")
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	ci := conv.CommentInput{Body: r.PostFormValue("body")}
	if t := r.PostFormValue("thread"); t != "" {
		id, err := uuid.Parse(t)
		if err != nil {
			s.finish(w, r, base, errString("Ese hilo no existe."), "")
			return
		}
		ci.ThreadID = &id
	}
	c, err := s.conv.AddComment(ctx, discussionSubject(ref, d.Number), convActor(u), ci)
	if err != nil {
		switch err {
		case conv.ErrEmpty, conv.ErrTooLong, conv.ErrBadThread:
			s.finish(w, r, base, errString(err.Error()), "")
		default:
			s.finish(w, r, base, err, "")
		}
		return
	}
	_ = s.q.TouchDiscussion(ctx, store.TouchDiscussionParams{ProjectID: d.ProjectID, Number: d.Number})
	http.Redirect(w, r, base+"#c-"+c.ID.String(), http.StatusSeeOther)
}

func (s *Server) discussionState(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
			s.fail(w, r, http.StatusForbidden, "Solo quien la abrió o quien modera", "")
			return
		}
		state := "cerrada"
		msg = "Discusión cerrada."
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
			s.finish(w, r, base, errString("Esta discusión se convirtió en un issue: el trabajo sigue allí."), "")
			return
		}
		var reason *string
		var original *int32
		if act == "reabrir" {
			state, msg = "abierta", "Discusión reabierta."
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
			s.fail(w, r, http.StatusForbidden, "Eso lo hace quien modera el proyecto", "")
			return
		}
		if act == "ocultar" {
			issue, titleStays, herr := s.hideDiscussion(ctx, d, u, "fuera-de-tema", s.hideRecorder(r, &ref.Org.ID, u, nil))
			msg = "Discusión oculta: solo la ve quien modera."
			switch {
			case herr != nil && issue != "":
				s.logErr(r, herr)
				err = errString("Ocultamos la discusión, pero no pudimos terminar de ocultar su copia en el issue " + issue + ". Revisa el issue; para repetirlo, pulsa «Mostrar» y después «Ocultar».")
			case herr != nil:
				err = herr
			case titleStays != "":
				s.avisoSet(w, "aviso", msg+" También quedó oculta la descripción del issue "+issue+". "+titleStays+", y un título no se puede ocultar: cámbialo.")
				msg = ""
			case issue != "":
				msg += " También quedó oculta la descripción del issue " + issue + ", que copiaba el texto."
			}
			break
		}
		switch act {
		case "bloquear":
			msg = "Discusión bloqueada: ya no admite respuestas."
			err = s.q.SetDiscussionLocked(ctx, store.SetDiscussionLockedParams{ProjectID: d.ProjectID, Number: d.Number, Locked: true})
		case "desbloquear":
			msg = "Discusión desbloqueada."
			err = s.q.SetDiscussionLocked(ctx, store.SetDiscussionLockedParams{ProjectID: d.ProjectID, Number: d.Number, Locked: false})
		case "fijar":
			msg = "Discusión fijada arriba de la lista y en el inicio del proyecto."
			var pinned int64 // cero: está oculta, quizá desde hace un instante
			pinned, err = s.q.SetDiscussionPinned(ctx, store.SetDiscussionPinnedParams{ProjectID: d.ProjectID, Number: d.Number, Pinned: true})
			if err == nil && pinned == 0 {
				err = errString("Una discusión oculta no se puede fijar.")
			}
		case "desfijar":
			msg = "Discusión desfijada."
			_, err = s.q.SetDiscussionPinned(ctx, store.SetDiscussionPinnedParams{ProjectID: d.ProjectID, Number: d.Number, Pinned: false})
		case "mostrar":
			ok, rerr := s.canShowDiscussion(ctx, ref, d, u.ID)
			if rerr != nil {
				s.finish(w, r, base, rerr, "")
				return
			}
			if !ok {
				s.fail(w, r, http.StatusForbidden, "No puedes restaurarla", "La ocultó otra persona y escribiste en ella.")
				return
			}
			msg = "Discusión visible otra vez."
			if d.ConvertedIssue != nil {
				msg += " Si la descripción del issue #" + strconv.Itoa(int(*d.ConvertedIssue)) + " quedó oculta, restáurala desde el issue."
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

func (s *Server) discussionAnswer(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	d, cat, ok := s.discussionOf(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	if cat.Kind != community.CatQuestion {
		s.finish(w, r, base, errString("Solo las preguntas tienen respuesta marcada."), "")
		return
	}
	if !(s.canModerate(ctx, &u, ref) || (d.AuthorID != nil && *d.AuthorID == u.ID)) {
		s.fail(w, r, http.StatusForbidden, "Solo quien preguntó o quien modera marca la respuesta", "")
		return
	}
	var answer *uuid.UUID
	if r.PostFormValue("quitar") == "" {
		id, err := uuid.Parse(r.PostFormValue("comentario"))
		valid := false
		if err == nil {
			if valid, err = s.com.AnswerVisible(ctx, d, id); err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos comprobar la respuesta", err.Error())
				return
			}
		}
		if !valid {
			s.finish(w, r, base, errString("La respuesta es un comentario directo de esta discusión, a la vista."), "")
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
	msg := "Marcada como la respuesta."
	if answer == nil {
		msg = "Quitaste la respuesta marcada."
	}
	s.finish(w, r, base, err, msg)
}

// ---------- reportar ----------

func discussionReportID(ref ProjectRef, n int32) string {
	return ref.Project.ID.String() + ":" + strconv.Itoa(int(n))
}

func (s *Server) reportDiscussionForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	d, _, ok := s.discussionOf(w, r, ref, *u)
	if !ok {
		return
	}
	pg := s.lite(w, r, ref, u, "discusiones", "Reportar", Crumb{Label: "Discusiones", Href: ref.Base() + "/discusiones"}, Crumb{Label: "Reportar"})
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	s.reportForm(w, r, pg, "la discusión «"+d.Title+"»", base+"/reportar", base, s.reportGoesTo(r.Context(), ref, d.AuthorID))
}

func (s *Server) reportDiscussionPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	_, err := s.com.Report(r.Context(), community.ReportInput{Reporter: *u, Kind: "discussion", TargetID: discussionReportID(ref, d.Number), Label: "Discusión #" + strconv.Itoa(int(d.Number)) + ": " + d.Title,
		Href: base, TargetUser: d.AuthorID, Project: &ref.Project.ID, Reason: reason, Detail: detail})
	s.reportDone(w, r, base, err)
}

// canShowDiscussion dice si by puede restaurar d: quien escribió en ella no restaura lo que ocultó otra persona (conv.ErrOwnRestore).
func (s *Server) canShowDiscussion(ctx context.Context, ref ProjectRef, d store.Discussion, by uuid.UUID) (bool, error) {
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
