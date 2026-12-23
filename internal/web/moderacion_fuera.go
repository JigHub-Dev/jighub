package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// La cola de lo que llega de fuera (community/outside.go) en la moderación del proyecto: se marca y se cierra de una vez, con
// motivo. Solo se cierra lo que está en la cola, con la regla de cada cosa.

func (s *Server) outsideClose(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	to := ref.Base() + "/moderacion"
	if !s.modOnly(w, r, ref, u) || !s.formOrFail(w, r) {
		return
	}
	picked := map[string][]int{}
	total := 0
	for _, field := range []string{"issue", "discusion", "propuesta"} {
		for _, v := range r.PostForm[field] {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				picked[field] = append(picked[field], n)
				total++
			}
		}
	}
	if total == 0 {
		s.finish(w, r, to, errString("No marcaste nada."), "")
		return
	}
	if total > community.MaxOutsideClose {
		s.finish(w, r, to, errString(fmt.Sprintf("De una vez se cierran hasta %d: marca menos.", community.MaxOutsideClose)), "")
		return
	}
	queue, err := s.com.Outside(ctx, ref.Project)
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	issueReason, talkReason, note := issues.NotPlanned, community.CloseOutdated, "Cerrada al revisar lo que llega de fuera: no se va a hacer."
	if formVal(r, "motivo") == "resuelto" {
		issueReason, talkReason, note = issues.Resolved, community.CloseResolved, "Cerrada al revisar lo que llega de fuera: ya está resuelto."
	}
	closed := map[string]int{}
	var failed []string
	run := func(field, name string, list []community.OutsideItem, closeOne func(int) error) {
		for _, n := range picked[field] {
			if !queue.Has(list, n) {
				failed = append(failed, fmt.Sprintf("%s #%d ya no está en la cola", name, n))
				continue
			}
			if err := closeOne(n); err != nil {
				s.logErr(r, err)
				failed = append(failed, fmt.Sprintf("no se pudo cerrar %s #%d", name, n))
				continue
			}
			closed[field]++
		}
	}
	run("issue", "el issue", queue.Issues, func(n int) error {
		return s.issues.Close(ctx, convProject(ref), n, convActor(*u), issueReason, 0)
	})
	run("discusion", "la discusión", queue.Discussions, func(n int) error {
		if err := s.com.CloseOutsideDiscussion(ctx, ref.Project, u.ID, n, talkReason); err != nil {
			return err
		}
		s.conv.Announce(ctx, discussionSubject(ref, int32(n)), convActor(*u), conv.OccurredDiscussionClosed)
		return nil
	})
	run("propuesta", "la propuesta", queue.Proposals, func(n int) error {
		return s.props.Close(ctx, ref.Project, *u, n, proposals.ReasonManual, note)
	})
	done := closed["issue"] + closed["discusion"] + closed["propuesta"]
	if done > 0 {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.outside.close", ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r),
			Detail: map[string]any{"issues": closed["issue"], "discusiones": closed["discusion"], "propuestas": closed["propuesta"], "motivo": issueReason}}.By(authz.ActorOf(*u)))
	}
	if len(failed) > 0 {
		s.finish(w, r, to, errString(fmt.Sprintf("Cerradas %d. Quedaron sin cerrar: %s.", done, strings.Join(failed, "; "))), "")
		return
	}
	s.finish(w, r, to, nil, fmt.Sprintf("Cerradas %d.", done))
}

// outsideAuthor nombra a quien abrió algo de la cola.
func outsideAuthor(x community.OutsideItem) string {
	if x.Agent {
		return "@" + x.Author + " (agente)"
	}
	return "@" + x.Author
}
