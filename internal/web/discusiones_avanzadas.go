package web

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Discusiones avanzadas: votos a favor, encuestas, convertir en issue, categorías editables y feed Atom (docs/COMUNIDAD-WEB.md).
// La base de las discusiones está en discusiones.go; aquí solo lo que se le añade.

func (s *Server) registerDiscusionesAvanzadas(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/discusiones.atom", s.project(s.discussionsAtom))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/voto", s.project(s.writer(authz.ProjectComment, s.discussionVote)))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/encuesta", s.project(s.writer(authz.ProjectComment, s.discussionPoll)))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/convertir", s.project(s.writer(authz.ProjectSettings, s.discussionConvert)))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/categoria", s.project(s.writer(authz.ProjectSettings, s.discussionRecategorize)))
	p.HandleFunc("POST /{org}/{proj}/issues/{n}/convertir", s.project(s.writer(authz.ProjectSettings, s.issueToDiscussion)))
	p.HandleFunc("GET /{org}/{proj}/ajustes/discusiones", s.project(s.discussionCategories))
	p.HandleFunc("POST /{org}/{proj}/ajustes/discusiones", s.project(s.discussionCategoryCreate))
	p.HandleFunc("POST /{org}/{proj}/ajustes/discusiones/{slug}", s.project(s.discussionCategoryAct))
}

// ---------- lo que se añade a la vista de una discusión ----------

// PollVM es una encuesta lista para pintar.
type PollVM struct {
	community.Poll
	Base     string
	CanVote  bool // persona con permiso, encuesta abierta y discusión sin bloquear
	CanClose bool // quien mantiene el proyecto
	LoggedIn bool
	Agent    bool // un agente no vota
	Locked   bool
}

// Summary es la línea bajo la encuesta.
func (p PollVM) Summary() string {
	st := "abierta"
	if p.Closed {
		st = "cerrada"
	}
	return countLabel(p.Total, "voto", "votos") + " · encuesta " + st
}

// CommentVotes y CommentVoted leen los votos de una respuesta por el id de su comentario.
func (vm DiscussionVM) CommentVotes(id string) int  { return vm.VoteCounts[id] }
func (vm DiscussionVM) CommentVoted(id string) bool { return vm.VoteMine[id] }

// loadDiscussionExtras completa la vista con los votos, la encuesta y el issue en que se convirtió.
func (s *Server) loadDiscussionExtras(ctx context.Context, vm *DiscussionVM, u *store.User) error {
	var viewer *uuid.UUID
	if u != nil {
		viewer = &u.ID
	}
	v, err := s.com.VotesOf(ctx, vm.D, viewer)
	if err != nil {
		return err
	}
	vm.VoteCounts, vm.VoteMine = map[string]int{}, map[string]bool{}
	for id, n := range v.Counts {
		vm.VoteCounts[id.String()] = n
	}
	for id := range v.Mine {
		vm.VoteMine[id.String()] = true
	}
	vm.Votes, vm.Voted = v.Counts[vm.D.ID], v.Mine[vm.D.ID]
	vm.CanVote = u != nil && u.Kind != "agent" && !vm.D.Locked && s.can(ctx, u, authz.ProjectComment, vm.Ref)
	if vm.D.Poll {
		p, err := s.com.PollOf(ctx, vm.D, viewer)
		if err != nil {
			return err
		}
		vm.Poll = &PollVM{Poll: p, Base: vm.Base, CanVote: vm.CanVote && !p.Closed, CanClose: vm.CanModerate, LoggedIn: u != nil, Agent: u != nil && u.Kind == "agent", Locked: vm.D.Locked}
	}
	if vm.D.ConvertedIssue != nil {
		vm.Converted = int(*vm.D.ConvertedIssue)
		vm.ConvertedHref = vm.Ref.Base() + "/issues/" + strconv.Itoa(vm.Converted)
	}
	vm.CanConvert = vm.CanModerate && vm.D.ConvertedIssue == nil && vm.D.FromIssue == nil
	return nil
}

// ---------- votos ----------

func (s *Server) discussionVote(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	d, _, ok := s.discussionOf(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	on := r.PostFormValue("accion") != "quitar"
	to := base
	var err error
	if t := r.PostFormValue("comentario"); t != "" {
		id, perr := uuid.Parse(t)
		if perr != nil {
			s.finish(w, r, base, errString("Ese comentario no es de esta discusión."), "")
			return
		}
		err = s.com.VoteComment(ctx, u, d, id, on)
		to = base + "#c-" + id.String()
	} else {
		err = s.com.VoteDiscussion(ctx, u, d, on)
	}
	s.finish(w, r, to, comErr(err), "")
}

// ---------- encuestas ----------

func (s *Server) discussionPoll(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	d, _, ok := s.discussionOf(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	to := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number)) + "#encuesta"
	var err error
	msg := ""
	switch act := r.PostFormValue("accion"); act {
	case "votar":
		id, perr := uuid.Parse(r.PostFormValue("opcion"))
		if perr != nil {
			s.finish(w, r, to, errString("Elige una opción para votar."), "")
			return
		}
		err, msg = s.com.VotePoll(ctx, u, d, id), "Tu voto quedó registrado."
	case "quitar":
		err, msg = s.com.UnvotePoll(ctx, u, d), "Quitaste tu voto."
	case "cerrar", "reabrir":
		if !s.canModerate(ctx, &u, ref) {
			s.fail(w, r, http.StatusForbidden, "Eso lo hace quien mantiene el proyecto", "")
			return
		}
		msg = "Encuesta cerrada: ya no admite votos."
		if act == "reabrir" {
			msg = "Encuesta reabierta."
		}
		err = s.com.SetPollClosed(ctx, d, act == "cerrar")
	default:
		s.notFound(w, r)
		return
	}
	s.finish(w, r, to, comErr(err), msg)
}

// ---------- convertir en issue ----------

func (s *Server) discussionConvert(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	d, cat, ok := s.discussionOf(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
	if !s.canModerate(ctx, &u, ref) {
		s.fail(w, r, http.StatusForbidden, "Convertir en issue lo hace quien mantiene el proyecto", "Los agentes no convierten discusiones.")
		return
	}
	sub, actor := discussionSubject(ref, d.Number), convActor(u)
	n, err := s.com.ConvertToIssue(ctx, ref.Project.ID, d.Number, func(ctx context.Context, d store.Discussion, claim func(context.Context, store.Querier, int32) error) (int32, error) {
		// El issue se arma antes de su transacción; LockForIssue vuelve a leer esto con las filas bloqueadas.
		src, err := s.com.IssueText(ctx, d)
		if err != nil {
			return 0, err
		}
		title, err := src.IssueTitle(r.PostFormValue("titulo"))
		if err != nil {
			return 0, err
		}
		body := src.Body
		note := fmt.Sprintf("Convertida desde la [discusión %d](%s) de %s, abierta por %s.", d.Number, base, cat.Name, src.AuthorName)
		if body != "" {
			body += conv.CopySeparator
		}
		labelIDs, err := s.usableDiscussionLabels(ctx, ref, d.Number)
		if err != nil {
			return 0, err
		}
		// Las etiquetas pasan en la misma transacción; con LabelIDs el aviso de issue nueva también las ve.
		is, err := s.issues.Create(ctx, convProject(ref), actor, issues.CreateInput{Title: title, Body: body + note, LabelIDs: labelIDs,
			Lock: s.com.LockForIssue(ref.Project.ID, d.Number, src),
			InTx: func(ctx context.Context, q store.Querier, n int) error {
				if err := community.CopyLabels(ctx, q, ref.Project.ID, "discussion", d.Number, "issue", int32(n), actor.Name); err != nil {
					return err
				}
				return claim(ctx, q, int32(n))
			}})
		if err != nil {
			return 0, err
		}
		return int32(is.Number), nil
	})
	if errors.Is(err, issues.ErrTitle) { // el que escribió quien modera
		err = errString(err.Error())
	}
	if err != nil {
		s.finish(w, r, base, comErr(err), "")
		return
	}
	// El enlace va fuera de la transacción del issue y ya no se puede reintentar la conversión: se termina aunque quien la
	// pidió se haya ido.
	after, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if lerr := s.conv.AddLink(after, sub, actor, "relates", "#"+strconv.Itoa(int(n))); lerr != nil {
		s.logErr(r, lerr) // el issue y el cierre ya están; solo falta el enlace de la línea de tiempo
	}
	s.finish(w, r, base, nil, "Convertida en el issue #"+strconv.Itoa(int(n))+". La discusión quedó cerrada.")
}

// ---------- categorías editables ----------

// CatAdminRow es una categoría en la pantalla de ajustes.
type CatAdminRow struct {
	Slug, Name, Help, Kind, KindLabel string
	Default, Archived, First, Last    bool
	Discussions                       int
}

// DiscussionCategoriesVM es la pantalla «Discusiones» de los ajustes del proyecto.
type DiscussionCategoriesVM struct {
	ProjectSettingsVM
	Rows  []CatAdminRow
	Max   int
	Kinds []CatKindOpt
}

// CatKindOpt es un tipo de categoría que se puede elegir al crear.
type CatKindOpt struct{ Value, Label string }

func (s *Server) discussionCategories(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "discusiones", "Discusiones")
	if !ok {
		return
	}
	ctx := r.Context()
	cats, err := s.com.Categories(ctx, ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las categorías", err.Error())
		return
	}
	per, _ := s.q.CountDiscussionsPerCategory(ctx, ref.Project.ID)
	n := map[uuid.UUID]int{}
	for _, p := range per {
		n[p.CategoryID] = int(p.N)
	}
	vm := DiscussionCategoriesVM{ProjectSettingsVM: base, Max: community.MaxCategories}
	for _, k := range []string{community.CatGeneral, community.CatQuestion, community.CatAnnouncement} {
		vm.Kinds = append(vm.Kinds, CatKindOpt{Value: k, Label: community.CategoryKindLabel(k)})
	}
	for i, c := range cats {
		vm.Rows = append(vm.Rows, CatAdminRow{Slug: c.Slug, Name: c.Name, Help: c.Description, Kind: c.Kind, KindLabel: community.CategoryKindLabel(c.Kind),
			Default: community.IsDefaultCategory(c.Slug), Archived: c.Archived, First: i == 0, Last: i == len(cats)-1, Discussions: n[c.ID]})
	}
	s.render(w, r, http.StatusOK, discussionCategoriesPage(vm))
}

// categoryAdmin comprueba que quien pide es una persona que mantiene el proyecto y lee el formulario.
func (s *Server) categoryAdmin(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (store.User, bool) {
	if u == nil {
		s.toLogin(w, r)
		return store.User{}, false
	}
	if !s.canModerate(r.Context(), u, ref) {
		s.fail(w, r, http.StatusForbidden, "Las categorías son de quien mantiene el proyecto", "Los agentes no las editan.")
		return store.User{}, false
	}
	if !s.formOrFail(w, r) {
		return store.User{}, false
	}
	return *u, true
}

func (s *Server) auditCategory(r *http.Request, ref ProjectRef, u store.User, slug string) {
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: "project.discussion.category", ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r), Detail: map[string]any{"categoria": slug}}.By(authz.ActorOf(u)))
}

func (s *Server) discussionCategoryCreate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	me, ok := s.categoryAdmin(w, r, ref, u)
	if !ok {
		return
	}
	c, err := s.com.CreateCategory(r.Context(), ref.Project.ID, r.PostFormValue("nombre"), r.PostFormValue("descripcion"), formVal(r, "tipo"))
	if err == nil {
		s.auditCategory(r, ref, me, c.Slug)
	}
	s.finish(w, r, ref.Base()+"/ajustes/discusiones", comErr(err), "Categoría creada.")
}

func (s *Server) discussionCategoryAct(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	me, ok := s.categoryAdmin(w, r, ref, u)
	if !ok {
		return
	}
	ctx, slug, pid := r.Context(), r.PathValue("slug"), ref.Project.ID
	var err error
	msg := ""
	switch r.PostFormValue("accion") {
	case "renombrar":
		err, msg = s.com.RenameCategory(ctx, pid, slug, r.PostFormValue("nombre"), r.PostFormValue("descripcion")), "Categoría guardada."
	case "subir":
		err, msg = s.com.MoveCategory(ctx, pid, slug, -1), "Orden cambiado."
	case "bajar":
		err, msg = s.com.MoveCategory(ctx, pid, slug, 1), "Orden cambiado."
	case "archivar":
		err, msg = s.com.ArchiveCategory(ctx, pid, slug, true), "Categoría archivada: ya no admite discusiones nuevas."
	case "restaurar":
		err, msg = s.com.ArchiveCategory(ctx, pid, slug, false), "Categoría restaurada."
	case "borrar":
		err, msg = s.com.DeleteCategory(ctx, pid, slug), "Categoría borrada."
	default:
		s.notFound(w, r)
		return
	}
	if err == nil {
		s.auditCategory(r, ref, me, slug)
	}
	s.finish(w, r, ref.Base()+"/ajustes/discusiones", comErr(err), msg)
}

// ---------- feed Atom ----------

// discussionsAtom es el feed de las discusiones nuevas de un proyecto público. Solo proyectos públicos y discusiones no ocultas:
// un proyecto privado, uno sin discusiones encendidas o una discusión oculta no dejan rastro.
func (s *Server) discussionsAtom(w http.ResponseWriter, r *http.Request, ref ProjectRef, _ *store.User) {
	if ref.Project.Visibility != authz.VisPublic || !ref.Project.DiscussionsOn {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	rows, err := s.q.ListDiscussionsFeed(ctx, store.ListDiscussionsFeedParams{ProjectID: ref.Project.ID, Limit: atomEntries})
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las discusiones", err.Error())
		return
	}
	keys := make([]string, len(rows))
	for i, d := range rows {
		keys[i] = strconv.Itoa(int(d.Number))
	}
	texts := map[string]string{}
	if len(keys) > 0 {
		descs, err := s.q.DiscussionDescriptions(ctx, store.DiscussionDescriptionsParams{ProjectID: ref.Project.ID, Keys: keys})
		if err != nil {
			s.logErr(r, err)
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las discusiones", err.Error())
			return
		}
		for _, d := range descs {
			texts[d.SubjectKey] = d.Body
		}
	}
	site := strings.TrimRight(s.cfg.BaseURL, "/")
	base := site + ref.Base()
	feed := atomFeed{
		Lang: "es", ID: base + "/discusiones", Title: "Discusiones de " + ref.Org.Slug + "/" + ref.Project.Slug,
		Subtitle: "Las discusiones que se abren en el proyecto, de la más nueva a la más vieja.",
		Links:    []atomLink{{Rel: "self", Type: "application/atom+xml", Href: base + "/discusiones.atom"}, {Rel: "alternate", Type: "text/html", Href: base + "/discusiones"}},
	}
	var newest time.Time
	for i, d := range rows {
		updated := d.LastActivityAt.Time
		if updated.After(newest) {
			newest = updated
		}
		href := base + "/discusiones/" + keys[i]
		raw := texts[keys[i]]
		html, err := md.Render(ctx, []byte(raw))
		if (err != nil && !errors.Is(err, md.ErrBusy)) || md.Waiting(html) { // un lector guarda lo que recibe: solo el resumen
			html = ""
		}
		summary := md.Excerpt(raw, 280)
		if summary == "" {
			summary = "Discusión " + keys[i] + " en " + d.CategoryName + "."
		}
		feed.Entries = append(feed.Entries, atomEntry{
			ID: href, Title: d.Title, Updated: atomTime(updated), Published: atomTime(d.CreatedAt.Time), Author: atomName{Name: d.AuthorName},
			Link: atomLink{Rel: "alternate", Type: "text/html", Href: href}, Category: &atomCat{Term: d.CategoryName},
			Summary: summary, Content: atomText{Type: "html", Body: html},
		})
	}
	if newest.IsZero() {
		newest = ref.Project.CreatedAt.Time
	}
	feed.Updated = atomTime(newest)

	h := w.Header()
	h.Set("Content-Type", "application/atom+xml; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "public, max-age=300")
	h.Set("Last-Modified", newest.UTC().Format(http.TimeFormat))
	if ims := r.Header.Get("If-Modified-Since"); ims != "" {
		if t, err := http.ParseTime(ims); err == nil && !newest.UTC().Truncate(time.Second).After(t) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	_, _ = w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	_ = enc.Encode(feed)
}

// discussionShell es el shell de la lista: en un proyecto público enlaza el feed Atom para los lectores de feeds.
func discussionShell(ctx context.Context, vm DiscussionsVM) ui.ShellProps {
	sp := shellProps(ctx, vm.Page, "")
	if vm.FeedHref != "" {
		sp = withFeed(sp, vm.FeedHref, "Discusiones de "+vm.Ref.Org.Slug+"/"+vm.Ref.Project.Slug)
	}
	return sp
}
