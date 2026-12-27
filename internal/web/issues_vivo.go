package web

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// liveOfIssue calcula el estado vivo. Un anónimo no ve carpetas, tareas ni reparos (decisión 7 de COMUNIDAD §3): sin cuenta el
// panel queda vacío y no se sondea.
func (s *Server) liveOfIssue(ctx context.Context, ref vbase.ProjectRef, u *store.User, i issues.Issue, lands []issues.LandLink) vbase.IssueLiveVM {
	vm := vbase.IssueLiveVM{Base: vbase.IssueBase(ref, i.Number), Proj: ref.Base(), Number: i.Number, Open: i.Open()}
	if !i.Open() || !s.isMember(ctx, ref.Project, u) {
		return vm
	}
	vm.Poll = true
	st, err := s.loadStatus(ctx, ref.Project)
	if err != nil {
		return vm
	}
	board := s.loadSwarmRaw(ctx, ref.Project)
	vm.Live = issues.LiveOf(jigd.Folders{Folders: st.Folders}, board.Concerns, st.Green, st.VerifyOn, ref.Project.Slug, i, lands)
	vm.Briefs = s.agentBriefs(ctx, ref, i, vm.Live, st.Prueba)
	return vm
}

func (s *Server) agentBriefs(ctx context.Context, ref vbase.ProjectRef, i issues.Issue, l issues.Live, pruebas jigd.Pruebas) []vbase.AgentBrief {
	if !s.jigFolders() || !l.Idle() {
		return nil
	}
	desc, err := s.conv.Description(ctx, issueSubject(ref, i.Number))
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer la descripción para el encargo", "error", err)
		return nil
	}
	url := strings.TrimSuffix(s.cfg.BaseURL, "/") + vbase.IssueBase(ref, i.Number)
	// La descripción la escribe quien abrió el issue o un miembro: basta mirar al autor. Sin cuenta (importado) no es miembro.
	outsider := true
	if i.AuthorID != nil {
		if author, err := s.q.GetUser(ctx, *i.AuthorID); err == nil {
			outsider = !s.isMember(ctx, ref.Project, &author)
		}
	}
	out := make([]vbase.AgentBrief, len(l.Agents))
	for k, a := range l.Agents {
		e := issues.Brief(ctx, a, ref.Project.JigdProject, url, i, desc.Raw, pruebas)
		out[k] = vbase.AgentBrief{Agent: a, Encargo: e, Outsider: outsider}
		if e.HiddenBody || e.HiddenOther {
			out[k].Written = md.MarkHidden(textos.EnjambreParteEncargoCabecera.T(ctx, a, i.Author.Name, i.Title) + desc.Raw)
		}
	}
	return out
}

// issueLive es el flujo SSE de la ficha: su conversación y, para quien tiene cuenta y por tanto ve «Trabajo en curso», lo que ese
// panel pinta (carpetas, lands, @verde y reparos). La pestaña abre un solo flujo, el de la ficha: el panel se refresca por él.
func (s *Server) issueLive(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	n, ok := issueNum(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	if !s.isMember(r.Context(), ref.Project, u) {
		s.streamLive(w, r, ref, "conversacion:issue", uint64(n), nil, nil)
		return
	}
	// Sin las fotos ni los tiempos de cada carpeta, que cambian seguido y no se ven en el panel.
	state := func(ctx context.Context) string {
		st, err := s.loadStatus(ctx, ref.Project)
		if err != nil {
			return ""
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d/%d", st.Tip, st.Green)
		for _, f := range st.Folders {
			v, _ := json.Marshal([]any{f.Folder, f.State, f.Agent, f.Task, f.Subtask})
			b.Write(v)
		}
		return b.String()
	}
	s.streamLive(w, r, ref, "conversacion:issue", uint64(n), state, func(sg live.Signal) bool { return sg.Kind == "land" || liveKinds[sg.Kind] })
}

// issueLiveFragment es lo que sondea la ficha: solo el panel.
func (s *Server) issueLiveFragment(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	n, ok := issueNum(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	i, err := s.issues.Load(ctx, convProject(ref), n)
	if err != nil {
		s.notFound(w, r)
		return
	}
	lands, err := s.issues.Lands(ctx, convProject(ref), n)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreParteNoLandsIssue.T(ctx), err.Error())
		return
	}
	s.touch(ref)
	s.fragment(w, r, http.StatusOK, vtrabajo.IssueLivePanel(s.liveOfIssue(ctx, ref, u, i, lands)))
}
