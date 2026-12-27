package vbase

import (
	"context"

	"jighub/internal/community"
	"jighub/internal/textos"
)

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
func (p PollVM) Summary(ctx context.Context) string {
	st := textos.IssuesDDiscEncuestaAbierta
	if p.Closed {
		st = textos.IssuesDDiscEncuestaCerrada
	}
	out := textos.IssuesDDiscNVotos.T(ctx, p.Total) + " · " + st.T(ctx)
	if p.Multiple {
		out = textos.IssuesDDiscNPersonas.T(ctx, p.Voters) + " · " + out + " · " + textos.IssuesDDiscVariasSobre.T(ctx)
	}
	if p.ClosesAt != nil && !p.Closed {
		out += " · " + textos.IssuesDDiscCierraEl.T(ctx, p.ClosesAt.Format("2006-01-02 15:04"))
	}
	return out
}

// CommentVotes y CommentVoted leen los votos de una respuesta por el id de su comentario.
func (vm DiscussionVM) CommentVotes(id string) int { return vm.VoteCounts[id] }

func (vm DiscussionVM) CommentVoted(id string) bool { return vm.VoteMine[id] }
