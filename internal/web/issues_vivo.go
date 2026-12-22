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
)

// IssueLiveVM es el panel vivo de la ficha de un issue: qué carpeta lo trabaja, los últimos lands de sus agentes, lo que espera
// @verde y los reparos abiertos. Es un fragmento que la ficha vuelve a pedir cada pocos segundos (livePoller, como Enjambre).
type IssueLiveVM struct {
	Base   string // /org/proyecto/issues/N
	Proj   string // /org/proyecto
	Number int
	Open   bool
	Poll   bool // la ficha lo sondea (issue abierto y quien mira es miembro conectado)
	Live   issues.Live
	Briefs []AgentBrief // el encargo de cada agente asignado, mientras nadie lo trabaja
}

// AgentBrief es el texto que se copia al encargo de un agente y lo que se avisa junto al botón.
type AgentBrief struct {
	Agent string
	issues.Encargo
	Outsider bool // quien abrió el issue no es miembro del proyecto
	// Written es el texto tal como está escrito, ya escapado y con lo invisible marcado. Solo si el encargo quitó algo.
	Written string
}

// liveOfIssue calcula el estado vivo. Un anónimo no ve carpetas, tareas ni reparos (decisión 7 de COMUNIDAD §3): sin cuenta el
// panel queda vacío y no se sondea.
func (s *Server) liveOfIssue(ctx context.Context, ref ProjectRef, u *store.User, i issues.Issue, lands []issues.LandLink) IssueLiveVM {
	vm := IssueLiveVM{Base: issueBase(ref, i.Number), Proj: ref.Base(), Number: i.Number, Open: i.Open()}
	if !i.Open() || !s.isMember(ctx, ref.Project, u) {
		return vm
	}
	vm.Poll = true
	st, err := s.loadStatus(ctx, ref.Project)
	if err != nil {
		return vm
	}
	raw := s.loadSwarmRaw(ctx, ref.Project)
	vm.Live = issues.LiveOf(jigd.Folders{Folders: st.Folders}, raw.Board.Concerns, st.Green, st.VerifyOn, ref.Project.Slug, i, lands)
	vm.Briefs = s.agentBriefs(ctx, ref, i, vm.Live, st.Prueba)
	return vm
}

func (s *Server) agentBriefs(ctx context.Context, ref ProjectRef, i issues.Issue, l issues.Live, pruebas jigd.Pruebas) []AgentBrief {
	if !s.jigFolders() || !l.Idle() {
		return nil
	}
	desc, err := s.conv.Description(ctx, issueSubject(ref, i.Number))
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer la descripción para el encargo", "error", err)
		return nil
	}
	url := strings.TrimSuffix(s.cfg.BaseURL, "/") + issueBase(ref, i.Number)
	// La descripción la escribe quien abrió el issue o un miembro: basta mirar al autor. Sin cuenta (importado) no es miembro.
	outsider := true
	if i.AuthorID != nil {
		if author, err := s.q.GetUser(ctx, *i.AuthorID); err == nil {
			outsider = !s.isMember(ctx, ref.Project, &author)
		}
	}
	out := make([]AgentBrief, len(l.Agents))
	for k, a := range l.Agents {
		e := issues.Brief(ctx, a, ref.Project.JigdProject, url, i, desc.Raw, pruebas)
		out[k] = AgentBrief{Agent: a, Encargo: e, Outsider: outsider}
		if e.HiddenBody || e.HiddenOther {
			out[k].Written = md.MarkHidden("Agente: " + a + "\nAutor: " + i.Author.Name + "\nTítulo: " + i.Title + "\n\n" + desc.Raw)
		}
	}
	return out
}

// issueLive es el flujo SSE de la ficha: su conversación y, para quien tiene cuenta y por tanto ve «Trabajo en curso», lo que ese
// panel pinta (carpetas, lands, @verde y reparos). La pestaña abre un solo flujo, el de la ficha: el panel se refresca por él.
func (s *Server) issueLive(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
func (s *Server) issueLiveFragment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los lands del issue", err.Error())
		return
	}
	s.touch(ref)
	s.render(w, r, http.StatusOK, issueLivePanel(s.liveOfIssue(ctx, ref, u, i, lands)))
}
