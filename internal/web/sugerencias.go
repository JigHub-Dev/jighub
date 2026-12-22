package web

// «Aplicar sugerencia»: el botón de un bloque ```suggestion (internal/md) envía aquí. En una propuesta lo puede pulsar quien hace
// `land` y su autora; sobre un cambio del tronco, quien hace `land` (las rutas y el permiso, en registerPropuestas).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func init() {
	for k, v := range map[string][2]string{
		"sugerencia-version": {"ok", "Sugerencia aplicada en una versión nueva de la propuesta."},
		"sugerencia-tronco":  {"ok", "Sugerencia aplicada: este es el cambio que entró."},
		"sugerencia-espera":  {"ok", "La sugerencia toca una zona protegida: quedó esperando aprobación y entrará cuando alguien la apruebe."},
	} {
		flashTexts[k] = v
	}
	auditLabels["code.suggestion"] = "Aplicó una sugerencia en el tronco"
}

// propViewer es quien mira la conversación de una propuesta: con el botón de aplicar si está abierta y es su autora o puede
// hacer `land`.
func (s *Server) propViewer(ctx context.Context, ref ProjectRef, u *store.User, pr proposals.Proposal) conv.Viewer {
	v := s.viewerOf(ctx, ref, u, s.can(ctx, u, authz.ProjectSettings, ref))
	v.Version = pr.Rev
	v.ProposalAuthor = u != nil && s.props.ActsForAuthor(ctx, u.ID, pr)
	v.ApplySuggestions = u != nil && pr.State == proposals.StateOpen && pr.PendingApproval == "" && s.canEditProp(ctx, ref, *u, pr)
	return v
}

// suggestionBlocked dice por qué en esta instalación no se puede aplicar una sugerencia sobre un cambio del tronco: con jigd por
// red jighub no escribe, y sin `act_as` no puede entrar la de otra persona. Solo pregunta a jig si hay alguna que pintar.
func (s *Server) suggestionBlocked(ctx context.Context, ref ProjectRef, u *store.User) func(own bool) string {
	why := sync.OnceValues(func() (string, string) {
		if s.props.DelegatesAuthor(ctx, ref.Project) {
			return "", ""
		}
		n := s.actAsNotice(ctx, u)
		msg := "Aquí no se puede aplicar la sugerencia de otra persona: a esta instalación le falta un permiso para anotar quién la escribió."
		switch {
		case n.Admin:
			msg += " En " + n.File + ", bajo [delegates], pon " + n.Allow + " y reinicia jigd."
		case n.Admins != "":
			msg += " Pídeselo a quien administra esta instalación: " + n.Admins + "."
		default:
			msg += " Pídeselo a quien administra esta instalación."
		}
		return msg, "" // la propia sí entra: no declara a otra persona
	})
	held := sync.OnceValue(func() bool { return s.reviewHeld(ctx, ref) })
	return func(own bool) string {
		if held() {
			return "Este proyecto exige revisión: la sugerencia no entra sola al tronco. Ponla con una propuesta."
		}
		others, mine := why()
		if own {
			return mine
		}
		return others
	}
}

// suggestionOf es la sugerencia que envía el botón de un bloque.
func (s *Server) suggestionOf(r *http.Request, sub conv.Subject, u store.User) (proposals.Suggestion, error) {
	return s.suggestionFor(r, sub, u, r.PathValue("id"), r.FormValue("bloque"), r.FormValue("rev"))
}

// suggestionFor busca el bloque que se quiere aplicar: el comentario tiene que abrir un hilo por línea de este sujeto, visible,
// enviado y sin resolver, y su revisión ser la que se vio.
func (s *Server) suggestionFor(r *http.Request, sub conv.Subject, u store.User, comment, blockText, revText string) (proposals.Suggestion, error) {
	gone := &proposals.Error{Msg: "Esa sugerencia ya no está disponible: el hilo se resolvió, se borró o se ocultó."}
	id, err := uuid.Parse(comment)
	if err != nil {
		return proposals.Suggestion{}, gone
	}
	block, err := strconv.Atoi(blockText)
	if err != nil {
		return proposals.Suggestion{}, gone
	}
	t, err := s.conv.LoadThread(r.Context(), sub, conv.Viewer{UserID: &u.ID}, id)
	if err != nil {
		return proposals.Suggestion{}, err
	}
	if t != nil && t.Root.Anchor != nil {
		root := t.Root
		// Lo que se aplica es el texto que se vio: si el comentario se editó después, no.
		if rev, err := strconv.Atoi(revText); err != nil || rev != root.Rev {
			return proposals.Suggestion{}, &proposals.Error{Msg: "La sugerencia cambió desde que la viste: léela otra vez y, si te sigue pareciendo bien, aplícala."}
		}
		original, ok := conv.SuggestedText(root.Anchor)
		blocks, err := md.SuggestionBlocks(r.Context(), []byte(root.Raw))
		if err != nil {
			return proposals.Suggestion{}, err
		}
		if !ok || t.Resolved || root.Pending || block < 0 || block >= len(blocks) {
			return proposals.Suggestion{}, gone
		}
		editors, err := s.conv.Editors(r.Context(), id)
		if err != nil {
			return proposals.Suggestion{}, err
		}
		return proposals.Suggestion{ID: id, Path: root.Anchor.Path, At: root.Anchor.Tx, Start: root.Anchor.Start, Line: root.Anchor.Line, Original: original,
			Lines: blocks[block], By: root.Author.Name, Editors: editors}, nil
	}
	return proposals.Suggestion{}, gone
}

// suggestionDone deja en el hilo en qué quedó y lo da por resuelto; si quien la aplicó es un agente y el hilo es ajeno, queda
// abierto con la respuesta. La sugerencia ya se aplicó: un fallo aquí solo se anota.
func (s *Server) suggestionDone(r *http.Request, sub conv.Subject, u store.User, id uuid.UUID, body string) {
	ctx, cancel := jigd.Uncut(r.Context())
	defer cancel()
	if _, err := s.conv.AddComment(ctx, sub, convActor(u), conv.CommentInput{Body: body, ThreadID: &id}); err != nil {
		s.logErr(r, err)
	}
	if err := s.conv.SetResolved(ctx, id, true, convActor(u)); err != nil && !errors.Is(err, conv.ErrNotYourThread) {
		s.logErr(r, err)
	}
}

func (s *Server) propSuggestion(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if !s.canEditProp(r.Context(), ref, u, pr) {
		s.deny(w, r, ref)
		return
	}
	// La memoria se pide antes del cerrojo: con él en la mano no se espera.
	ctx, release, err := s.props.ReserveChange(r.Context(), pr)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	r = r.WithContext(ctx)
	sub := propSubject(s, r.Context(), ref, pr.Number)
	defer s.props.LockSuggestions(sub.Project.ID, sub.Kind, sub.Key)()
	sg, err := s.suggestionOf(r, sub, u)
	var next proposals.Proposal
	if err == nil {
		version, _ := strconv.Atoi(r.FormValue("version"))
		next, err = s.props.ApplySuggestion(r.Context(), ref.Project, u, pr.Number, version, sg)
	}
	if err != nil {
		if proposals.IsUserError(err) {
			s.propPage(w, r, ref, &u, pr, "resumen", err.Error(), limitStatus(w, r, err, statusRejected))
			return
		}
		if s.overLimit(w, r, err) {
			return
		}
		s.logErr(r, err)
		s.jigdFail(w, r, err)
		return
	}
	s.suggestionDone(r, sub, u, sg.ID, fmt.Sprintf("Aplicada en la versión %d de la propuesta.", next.Rev))
	s.setFlash(w, "sugerencia-version")
	http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number), http.StatusSeeOther)
}

func (s *Server) changeSuggestion(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	ctx, release, err := proposals.ReserveFiles(r.Context(), 1) // antes del cerrojo
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	r = r.WithContext(ctx)
	sub := landSubject(ref, tx)
	defer s.props.LockSuggestions(sub.Project.ID, sub.Kind, sub.Key)()
	change := ref.Base() + "/cambio/" + strconv.FormatUint(tx, 10)
	sg, err := s.suggestionOf(r, sub, u)
	var out proposals.AppliedChange
	if err == nil {
		sg.At = tx
		out, err = s.props.ApplySuggestionToChange(r.Context(), ref.Project, u, sg)
	}
	if err != nil {
		if s.overLimit(w, r, err) {
			return
		}
		msg := err.Error()
		if !proposals.IsUserError(err) {
			s.logErr(r, err)
			s.jigdFail(w, r, err)
			return
		}
		status := limitStatus(w, r, err, statusRejected)
		vm := ErrVM{Page: Page{Title: "La sugerencia no se aplicó", User: &u}, Code: status, Head: "La sugerencia no se aplicó", Detail: msg}
		var notice *ActAsNotice
		if msg == proposals.ActAsMessage {
			notice = s.actAsNotice(r.Context(), &u)
		}
		s.render(w, r, status, sugerenciaRechazada(vm, change+"#c-"+r.PathValue("id"), notice))
		return
	}
	s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: "code.suggestion", ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		Detail: map[string]any{"path": sg.Path, "from_tx": tx, "tx": out.Tx, "approval": out.Approval, "suggested_by": sg.By}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	if out.Approval != "" {
		s.suggestionDone(r, sub, u, sg.ID, "Enviada al tronco: espera la aprobación de una zona protegida.")
		s.setFlash(w, "sugerencia-espera")
		http.Redirect(w, r, change, http.StatusSeeOther)
		return
	}
	s.suggestionDone(r, sub, u, sg.ID, fmt.Sprintf("Aplicada en @%d.", out.Tx))
	s.setFlash(w, "sugerencia-tronco")
	http.Redirect(w, r, ref.Base()+"/cambio/"+strconv.FormatUint(out.Tx, 10), http.StatusSeeOther)
}
