package proposals

// Cuánto lleva una cuenta de los topes de propuestas («jh topes»): las mismas consultas y los mismos topes que topes.go, sin
// apuntar ni gastar nada.

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// AccountUsage es lo que u lleva gastado sin mirar un proyecto: aparte lo de donde puede entrar cambios y lo de donde no, que
// se cuentan por separado. Vacío para la administración de la instalación, que está exenta.
func (s *Service) AccountUsage(ctx context.Context, u store.User) ([]tope.Consumo, error) {
	if u.IsInstanceAdmin && !authz.UnmarkedAdmin(ctx, u.ID) {
		return nil, nil
	}
	pay := payerOf(store.Project{}, u)
	account := pay.org
	if pay.user != nil {
		account = pay.user
	}
	outside := uploader{account: *account, proposalsDay: MemberProposalsPerDay, revisionsDay: MemberRevisionsPerDay}
	if s.community != nil {
		q, _, err := s.community.QuotasOf(ctx, u)
		if err != nil {
			return nil, err
		}
		outside.proposalsDay, outside.revisionsDay = q.ProposalsPerDay, q.RevisionsPerDay
	}
	member := uploader{account: *account, member: true, proposalsDay: MemberProposalsPerDay, revisionsDay: MemberRevisionsPerDay}
	out, err := s.usage(ctx, member, "", " (donde puedes entrar cambios)") // idioma: no (solo la API y jh)
	if err != nil {
		return nil, err
	}
	rest, err := s.usage(ctx, outside, "_outside", " (donde no puedes entrar cambios)") // idioma: no (solo la API y jh)
	return append(out, rest...), err
}

// ProjectUsage son los topes que le tocan a u en el proyecto, con las propuestas que tiene abiertas en él.
func (s *Service) ProjectUsage(ctx context.Context, p store.Project, u store.User) ([]tope.Consumo, error) {
	w, err := s.uploaderOf(ctx, p, u)
	if err != nil {
		return nil, err
	}
	var out []tope.Consumo
	if !w.admin {
		if out, err = s.usage(ctx, w, "", ""); err != nil {
			return nil, err
		}
	}
	n, err := openCount(ctx, s.q, p, u)
	if err != nil {
		return nil, err
	}
	limit := s.openCap(ctx, p, u)
	out = append(out, tope.Counted("open_proposals", "Propuestas abiertas a la vez en este proyecto", int64(limit.most), n, // idioma: no (solo la API y jh)
		"Se libera al unirse o cerrarse alguna.")) // idioma: no (solo la API y jh)
	if limit.orgMost > 0 {
		ofOrg, err := orgOpenCount(ctx, s.q, p, u)
		if err != nil {
			return nil, err
		}
		out = append(out, tope.Counted("open_proposals_org", "Propuestas abiertas a la vez en toda la organización", int64(limit.orgMost), ofOrg, // idioma: no (solo la API y jh)
			"Se libera al unirse o cerrarse alguna.")) // idioma: no (solo la API y jh)
	}
	return out, nil
}

// OrgUsage es lo que llevan los agentes de la organización, que cuentan contra ella, donde pueden entrar cambios.
func (s *Service) OrgUsage(ctx context.Context, org uuid.UUID) ([]tope.Consumo, error) {
	return s.usage(ctx, uploader{account: org, member: true, proposalsDay: MemberProposalsPerDay, revisionsDay: MemberRevisionsPerDay}, "", "")
}

func (s *Service) usage(ctx context.Context, w uploader, key, label string) ([]tope.Consumo, error) {
	now := s.now()
	attempts, err := s.q.ListProposalAttemptTimes(ctx, w.account)
	if err != nil {
		return nil, err
	}
	at := make([]time.Time, len(attempts))
	for i, t := range attempts {
		at[i] = t.Time
	}
	proposals, revisions, err := revisionTimes(ctx, s.q, w.account, !w.member, now)
	if err != nil {
		return nil, err
	}
	return []tope.Consumo{
		tope.Windowed("proposal_attempts"+key, "Peticiones de propuestas o versiones cada 10 minutos"+label, attemptsMost(w.member), at, attemptWindow, now), // idioma: no (solo la API y jh)
		tope.Windowed("proposals_day"+key, "Propuestas nuevas en 24 horas"+label, w.proposalsDay, proposals, 24*time.Hour, now),                              // idioma: no (solo la API y jh)
		tope.Windowed("proposal_revisions_day"+key, "Versiones de propuestas en 24 horas"+label, w.revisionsDay, revisions, 24*time.Hour, now),               // idioma: no (solo la API y jh)
	}, nil
}
