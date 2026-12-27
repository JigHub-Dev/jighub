package web

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// La cola de lo que llega de fuera (community/outside.go) en la moderación del proyecto: se marca y se cierra de una vez, con
// motivo. Solo se cierra lo que está en la cola, con la regla de cada cosa.

func (s *Server) outsideClose(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
		s.finish(w, r, to, errString(textos.OrgDNothingChecked.T(ctx)), "")
		return
	}
	if total > community.MaxOutsideClose {
		s.finish(w, r, to, errString(textos.OrgDCloseAtOnce.T(ctx, community.MaxOutsideClose)), "")
		return
	}
	queue, err := s.com.Outside(ctx, ref.Project)
	if err != nil {
		s.finish(w, r, to, err, "")
		return
	}
	issueReason, talkReason, note := issues.NotPlanned, community.CloseOutdated, textos.OrgDOutsideWontDo.En(idioma.ES)
	if formVal(r, "motivo") == "resuelto" {
		issueReason, talkReason, note = issues.Resolved, community.CloseResolved, textos.OrgDOutsideResolved.En(idioma.ES)
	}
	closed := map[string]int{}
	var failed []string
	run := func(field, name string, list []community.OutsideItem, closeOne func(int) error) {
		for _, n := range picked[field] {
			if !queue.Has(list, n) {
				failed = append(failed, textos.OrgDNotInQueue.T(ctx, name, n))
				continue
			}
			if err := closeOne(n); err != nil {
				s.logErr(r, err)
				failed = append(failed, textos.OrgDCouldNotClose.T(ctx, name, n))
				continue
			}
			closed[field]++
		}
	}
	run("issue", textos.OrgDTheIssue.T(ctx), queue.Issues, func(n int) error {
		return s.issues.Close(ctx, convProject(ref), n, convActor(*u), issueReason, 0)
	})
	run("discusion", textos.OrgDTheDiscussion.T(ctx), queue.Discussions, func(n int) error {
		if err := s.com.CloseOutsideDiscussion(ctx, ref.Project, u.ID, n, talkReason); err != nil {
			return err
		}
		s.conv.Announce(ctx, discussionSubject(ref, int32(n)), convActor(*u), conv.OccurredDiscussionClosed)
		return nil
	})
	run("propuesta", textos.OrgDTheProposal.T(ctx), queue.Proposals, func(n int) error {
		return s.props.Close(ctx, ref.Project, *u, n, proposals.ReasonManual, note)
	})
	done := closed["issue"] + closed["discusion"] + closed["propuesta"]
	if done > 0 {
		s.audit.Log(ctx, audit.Event{OrgID: &ref.Org.ID, Action: "moderation.outside.close", ResourceKind: "project", ResourceID: ref.Project.ID.String(), IP: clientIP(r),
			Detail: map[string]any{"issues": closed["issue"], "discusiones": closed["discusion"], "propuestas": closed["propuesta"], "motivo": issueReason}}.By(authz.ActorOf(*u)))
	}
	if len(failed) > 0 {
		s.finish(w, r, to, errString(textos.OrgDClosedSomeFailed.T(ctx, done, strings.Join(failed, "; "))), "")
		return
	}
	s.finish(w, r, to, nil, textos.OrgDClosedCount.T(ctx, done))
}
