package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// Discusiones avanzadas: votos a favor, encuestas, convertir en issue, categorías editables (docs/COMUNIDAD-WEB.md). El canal Atom está en canales.go.
// La base de las discusiones está en discusiones.go; aquí solo lo que se le añade.

func (s *Server) registerDiscusionesAvanzadas(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/discusiones.atom", s.project(s.discussionsAtom))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/voto", s.project(s.writer(authz.ProjectComment, s.discussionVote)))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/encuesta", s.project(s.writer(authz.ProjectComment, s.discussionPoll)))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/convertir", s.project(s.writer(authz.ProjectSettings, s.discussionConvert)))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/categoria", s.project(s.writer(authz.ProjectSettings, s.discussionRecategorize)))
	p.HandleFunc("POST /{org}/{proj}/issues/{n}/convertir", s.project(s.writer(authz.ProjectSettings, s.issueToDiscussion)))
	p.HandleFunc("POST /{org}/{proj}/issues/{n}/deshacer-conversion", s.project(s.writer(authz.ProjectSettings, s.undoIssueToDiscussion)))
	p.HandleFunc("GET /{org}/{proj}/ajustes/discusiones", s.project(s.discussionCategories))
	p.HandleFunc("POST /{org}/{proj}/ajustes/discusiones", s.project(s.discussionCategoryCreate))
	p.HandleFunc("POST /{org}/{proj}/ajustes/discusiones-inactivas", s.project(s.discussionInactivitySave)) // inactivas.go
	p.HandleFunc("POST /{org}/{proj}/ajustes/discusiones/{slug}", s.project(s.discussionCategoryAct))
}

// ---------- lo que se añade a la vista de una discusión ----------

// loadDiscussionExtras completa la vista con los votos, la encuesta y el issue en que se convirtió.
func (s *Server) loadDiscussionExtras(ctx context.Context, vm *vbase.DiscussionVM, u *store.User) error {
	var viewer *uuid.UUID
	if u != nil {
		viewer = &u.ID
	}
	var v community.DiscussionVotes
	var poll community.Poll
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { v, err = s.com.VotesOf(ctx, vm.D, viewer); return err },
		func(ctx context.Context) (err error) {
			if vm.D.Poll {
				poll, err = s.com.PollOf(ctx, vm.D, viewer)
			}
			return err
		},
	); err != nil {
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
	vm.CanVote = u != nil && u.Kind != "agent" && !vm.D.Locked && !discussionsLocked(vm.Ref.Project) && s.can(ctx, u, authz.ProjectComment, vm.Ref)
	if vm.D.Poll {
		vm.Poll = &vbase.PollVM{Poll: poll, Base: vm.Base, CanVote: vm.CanVote && !poll.Closed, CanClose: vm.CanModerate, LoggedIn: u != nil, Agent: u != nil && u.Kind == "agent", Locked: vm.D.Locked}
	}
	if vm.D.ConvertedIssue != nil {
		vm.Converted = int(*vm.D.ConvertedIssue)
		vm.ConvertedHref = vm.Ref.Base() + "/issues/" + strconv.Itoa(vm.Converted)
	}
	vm.CanConvert = vm.CanModerate && vm.D.ConvertedIssue == nil && vm.D.FromIssue == nil
	return nil
}

// ---------- votos ----------

func (s *Server) discussionVote(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
			s.finish(w, r, base, errString(textos.IssuesDDiscComentarioAjeno.T(ctx)), "")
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

func (s *Server) discussionPoll(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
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
		var picks []uuid.UUID
		for _, v := range r.PostForm["opcion"] {
			id, perr := uuid.Parse(v)
			if perr != nil {
				s.finish(w, r, to, errString(textos.IssuesDDiscEligeParaVotar.T(ctx)), "")
				return
			}
			picks = append(picks, id)
		}
		if len(picks) == 0 {
			s.finish(w, r, to, errString(textos.IssuesDDiscEligeParaVotar.T(ctx)), "")
			return
		}
		err, msg = s.com.VotePollMany(ctx, u, d, picks), textos.IssuesDDiscFlashVoto.T(ctx)
	case "quitar":
		err, msg = s.com.UnvotePoll(ctx, u, d), textos.IssuesDDiscFlashSinVoto.T(ctx)
	case "cerrar", "reabrir":
		if !s.canModerate(ctx, &u, ref) {
			s.fail(w, r, http.StatusForbidden, textos.IssuesDDiscSoloMantiene.T(ctx), "")
			return
		}
		msg = textos.IssuesDDiscFlashEncuestaCerrada.T(ctx)
		if act == "reabrir" {
			msg = textos.IssuesDDiscFlashEncuestaReabierta.T(ctx)
		}
		err = s.com.SetPollClosed(ctx, d, act == "cerrar")
	default:
		s.notFound(w, r)
		return
	}
	s.finish(w, r, to, comErr(err), msg)
}

// ---------- convertir en issue ----------

func (s *Server) discussionConvert(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	d, cat, ok := s.discussionOf(w, r, ref, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	base := ref.Base() + "/discusiones/" + strconv.Itoa(int(d.Number))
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
		err = errString(idioma.Mensaje(r.Context(), err))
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
	s.finish(w, r, base, nil, textos.IssuesDDiscFlashEnIssue.T(ctx, int(n)))
}

// ---------- categorías editables ----------

func (s *Server) discussionCategories(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "discusiones", textos.IssuesDDiscTitulo.T(r.Context()))
	if !ok {
		return
	}
	ctx := r.Context()
	cats, err := s.com.Categories(ctx, ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoLeerCategorias.T(ctx), err.Error())
		return
	}
	per, _ := s.q.CountDiscussionsPerCategory(ctx, ref.Project.ID)
	n := map[uuid.UUID]int{}
	for _, p := range per {
		n[p.CategoryID] = int(p.N)
	}
	vm := vtrabajo.DiscussionCategoriesVM{ProjectSettingsVM: base, Max: community.MaxCategories}
	for _, k := range []string{community.CatGeneral, community.CatQuestion, community.CatAnnouncement, community.CatPoll} {
		vm.Kinds = append(vm.Kinds, vtrabajo.CatKindOpt{Value: k, Label: categoryKindText(ctx, k)})
	}
	for i, c := range cats {
		vm.Rows = append(vm.Rows, vtrabajo.CatAdminRow{Slug: c.Slug, Name: c.Name, Help: c.Description, Kind: c.Kind, KindLabel: categoryKindText(ctx, c.Kind),
			Default: community.IsDefaultCategory(c.Slug), Archived: c.Archived, First: i == 0, Last: i == len(cats)-1, Discussions: n[c.ID]})
	}
	if vm.Quiet, err = s.com.Inactivity(ctx, ref.Project.ID); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesDDiscNoLeerPlazos.T(ctx), err.Error())
		return
	}
	s.render(w, r, http.StatusOK, vtrabajo.DiscussionCategoriesPage(vm))
}

// categoryKindText es el tipo de una categoría como se lee.
func categoryKindText(ctx context.Context, kind string) string {
	switch kind {
	case community.CatQuestion:
		return textos.IssuesDDiscTipoPregunta.T(ctx)
	case community.CatAnnouncement:
		return textos.IssuesDDiscTipoAnuncio.T(ctx)
	case community.CatPoll:
		return textos.IssuesDDiscTipoEncuesta.T(ctx)
	}
	return textos.IssuesDDiscTipoLibre.T(ctx)
}

// categoryAdmin comprueba que quien pide es una persona que mantiene el proyecto y lee el formulario.
func (s *Server) categoryAdmin(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (store.User, bool) {
	if u == nil {
		s.toLogin(w, r)
		return store.User{}, false
	}
	if !s.canModerate(r.Context(), u, ref) {
		s.fail(w, r, http.StatusForbidden, textos.IssuesDDiscCategoriasDeQuien.T(r.Context()), textos.IssuesDDiscAgentesNoEditan.T(r.Context()))
		return store.User{}, false
	}
	if !s.formOrFail(w, r) {
		return store.User{}, false
	}
	return *u, true
}

func (s *Server) auditCategory(r *http.Request, ref vbase.ProjectRef, u store.User, slug string) {
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: "project.discussion.category", ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r), Detail: map[string]any{"categoria": slug}}.By(authz.ActorOf(u)))
}

func (s *Server) discussionCategoryCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	me, ok := s.categoryAdmin(w, r, ref, u)
	if !ok {
		return
	}
	c, err := s.com.CreateCategory(r.Context(), ref.Project.ID, r.PostFormValue("nombre"), r.PostFormValue("descripcion"), formVal(r, "tipo"))
	if err == nil {
		s.auditCategory(r, ref, me, c.Slug)
	}
	s.finish(w, r, ref.Base()+"/ajustes/discusiones", comErr(err), textos.IssuesDDiscFlashCatCreada.T(r.Context()))
}

func (s *Server) discussionCategoryAct(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	me, ok := s.categoryAdmin(w, r, ref, u)
	if !ok {
		return
	}
	ctx, slug, pid := r.Context(), r.PathValue("slug"), ref.Project.ID
	var err error
	msg := ""
	switch r.PostFormValue("accion") {
	case "renombrar":
		err, msg = s.com.RenameCategory(ctx, pid, slug, r.PostFormValue("nombre"), r.PostFormValue("descripcion")), textos.IssuesDDiscFlashCatGuardada.T(ctx)
	case "subir":
		err, msg = s.com.MoveCategory(ctx, pid, slug, -1), textos.IssuesDDiscFlashOrden.T(ctx)
	case "bajar":
		err, msg = s.com.MoveCategory(ctx, pid, slug, 1), textos.IssuesDDiscFlashOrden.T(ctx)
	case "archivar":
		err, msg = s.com.ArchiveCategory(ctx, pid, slug, true), textos.IssuesDDiscFlashCatArchivada.T(ctx)
	case "restaurar":
		err, msg = s.com.ArchiveCategory(ctx, pid, slug, false), textos.IssuesDDiscFlashCatRestaurada.T(ctx)
	case "borrar":
		err, msg = s.com.DeleteCategory(ctx, pid, authz.ActorOf(*u), slug), textos.IssuesDDiscFlashCatBorrada.T(ctx)
	default:
		s.notFound(w, r)
		return
	}
	if err == nil {
		s.auditCategory(r, ref, me, slug)
	}
	s.finish(w, r, ref.Base()+"/ajustes/discusiones", comErr(err), msg)
}
