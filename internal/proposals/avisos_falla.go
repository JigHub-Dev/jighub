package proposals

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// titleVerifyFailed es la comprobación «verde» cuando el verificador abrió un incidente en el tronco de la propuesta.
const titleVerifyFailed = "Verificación previa: falló" // idioma: no (título guardado de la comprobación)

// tellBroken avisa a quien propuso (o responde por su agente) de que la propuesta dejó de entrar limpia o de que no pasó la
// verificación previa: quien la subió la daba por buena y no tiene por qué volver a mirarla. Una vez por versión y motivo (la
// Key del evento), también si dos pasos lo ven a la vez. Un borrador y lo que no es del autor (sin permiso de jig) no avisan.
func (s *Service) tellBroken(ctx context.Context, p store.Project, pr Proposal, checks []Check) {
	if s.hub == nil || pr.State != StateOpen || pr.Draft {
		return
	}
	for _, c := range checks {
		var what idioma.Texto
		var kind string
		switch {
		case c.State != "fail":
			continue
		case c.Name == "aplica":
			what, kind = textos.RevisionAgentesFallaNoEntra, "no-entra"
		case c.Name == "verde" && c.Title == titleVerifyFailed:
			what, kind = textos.RevisionAgentesFallaVerificacion, "verificacion"
		default:
			continue
		}
		row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(pr.Number)})
		if err != nil {
			return
		}
		t, ok := recipientOf(row)
		if !ok || s.muted(ctx, p, pr.Number, t) {
			return
		}
		s.publish(ctx, nil, notify.Event{
			Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{t}, Actor: "jighub", Subject: subjectOf(row.Number),
			Title: fmt.Sprintf("#%d %s: %s", row.Number, what.T(s.languageOf(ctx, t)), row.Title), Body: excerpt(c.Detail, 200),
			Href: s.Href(ctx, p, pr.Number), Key: fmt.Sprintf("propuesta:%s:%d:%s:v%d", p.ID, row.Number, kind, pr.Rev),
			Data: map[string]any{"number": row.Number}, Mail: notify.CatReview,
		})
	}
}

// askRunAgain avisa a quien había aprobado correr las pruebas de que la versión nueva vuelve a esperarle: la aprobación vale para
// la versión que se miró y sin otra no se prueba. cur es la propuesta antes de subirla. Devuelve a quién avisó.
func (s *Service) askRunAgain(ctx context.Context, p store.Project, by store.User, cur Proposal) []uuid.UUID {
	if s.hub == nil || s.access == nil || cur.ChecksOK == "" || cur.ChecksOK == by.Handle {
		return nil
	}
	pr, err := s.Get(ctx, p, cur.Number)
	if err != nil || pr.Draft || !s.NeedsRunApproval(ctx, p, pr) {
		return nil
	}
	u, err := s.q.GetUserByHandle(ctx, cur.ChecksOK)
	if err != nil || u.DisabledAt.Valid || s.muted(ctx, p, pr.Number, u.ID) {
		return nil
	}
	if role, err := s.access.ProjectRole(ctx, authz.ActorOf(u), authz.ProjectRes(p)); err != nil || !role.AtLeast(authz.RoleContributor) {
		return nil // ya no podría aprobarlas
	}
	s.publish(ctx, &by.ID, notify.Event{
		Project: p, Kind: notify.KindProposal, Targets: []uuid.UUID{u.ID}, Actor: by.Handle, Subject: subjectOf(int32(pr.Number)),
		Title: textos.RevisionAgentesFallaOtraVezPruebas.T(idioma.Con(ctx, u.Language), pr.Number, pr.Title),
		Href:  s.Href(ctx, p, pr.Number), Key: fmt.Sprintf("propuesta:%s:%d:pruebas:v%d", p.ID, pr.Number, pr.Rev),
		Data: map[string]any{"number": pr.Number, "te_espera": true}, Mail: notify.CatReview,
	})
	return []uuid.UUID{u.ID}
}
