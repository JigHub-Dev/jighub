package web

// «Tu arreglo ya está puesto»: al acabar bien un despliegue en el último entorno del proyecto, quien abrió cada issue que
// esos cambios corrigen recibe un aviso. El texto lleva el número, el entorno y el @N, nunca el título.

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/deployments"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// maxFixNotices acota los avisos de un solo despliegue.
const maxFixNotices = 30

func (s *Server) fixShippedNotice(ctx context.Context, p store.Project, d deployments.Deployment, who deployments.Who) {
	if s.vivo.hub == nil || d.State != deployments.StateOK || d.Rollback {
		return
	}
	// Solo el último entorno: con avisos en cada escalón, el mismo arreglo llegaría varias veces.
	envs, err := s.deploys.Environments(ctx, p)
	if err != nil || len(envs) == 0 {
		return
	}
	last := envs[0]
	for _, e := range envs[1:] {
		if e.Position >= last.Position {
			last = e
		}
	}
	if last.Name != d.Environment {
		return
	}
	// En el primer despliegue del entorno no se sabe qué es nuevo: no se avisa de toda la historia.
	before, err := s.deploys.Before(ctx, p, d)
	if err != nil || before == 0 || before >= d.Tx {
		return
	}
	rows, err := s.q.ListIssuesOfLands(ctx, store.ListIssuesOfLandsParams{ProjectID: p.ID, AfterTx: int64(before), ToTx: int64(d.Tx)})
	if err != nil {
		slog.WarnContext(ctx, "despliegues: no se pudieron leer los arreglos", "error", err)
		return
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		slog.WarnContext(ctx, "despliegues: sin organización para el aviso", "error", err)
		return
	}
	cp := conv.Project{ID: p.ID, OrgID: p.OrgID, OrgSlug: org.Slug, Slug: p.Slug}
	seen := map[int32]bool{}
	for _, r := range rows {
		if seen[r.Number] || r.State != "closed" || len(seen) >= maxFixNotices {
			continue
		}
		seen[r.Number] = true
		to, ok := s.fixShippedTarget(ctx, p, cp, int(r.Number))
		if !ok || to == who.Actor.ID {
			continue
		}
		number := strconv.Itoa(int(r.Number))
		in := s.taskLang(ctx, []uuid.UUID{to})
		ev := notify.Event{Project: p, Kind: notify.KindDeployment, Tx: d.Tx, Actor: who.Actor.Handle,
			Subject: "despliegue " + d.ID.String() + " issue " + number, Targets: []uuid.UUID{to},
			Title: textos.EntregaBArregloYa.T(in, number, d.Environment),
			Body:  textos.EntregaBSePuso.T(in, d.Tx),
			Href:  "/" + org.Slug + "/" + p.Slug + "/issues/" + number,
			Key:   "arreglo:" + d.Environment + ":" + number + ":" + strconv.FormatUint(uint64(r.Tx), 10)}
		if _, err := s.vivo.hub.Publish(ctx, ev); err != nil {
			slog.WarnContext(ctx, "despliegues: no se pudo avisar del arreglo", "issue", number, "error", err)
		}
	}
}

// fixShippedTarget es la persona a quien contarle que el issue ya está puesto: quien lo abrió o, si fue un agente, quien
// responde por él. Con falso no hay a quién, o no puede ver los despliegues.
func (s *Server) fixShippedTarget(ctx context.Context, p store.Project, cp conv.Project, number int) (uuid.UUID, bool) {
	i, err := s.issues.Get(ctx, cp, number)
	if err != nil || i.AuthorID == nil {
		return uuid.Nil, false
	}
	u, err := s.q.GetUser(ctx, *i.AuthorID)
	if err == nil && u.Kind == "agent" {
		if u.ResponsibleUserID == nil {
			return uuid.Nil, false
		}
		u, err = s.q.GetUser(ctx, *u.ResponsibleUserID)
	}
	if err != nil || !s.deploys.CanView(ctx, authz.ActorOf(u), p) {
		return uuid.Nil, false
	}
	return u.ID, true
}
