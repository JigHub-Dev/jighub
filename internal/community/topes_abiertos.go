package community

// Topes de cosas abiertas a la vez para quien no es del proyecto (docs/diseno/COMUNIDAD.md §6.3). Los pone una persona que
// mantiene (o, para todos los proyectos juntos, quien dirige la organización); apagados mientras nadie los ponga. El de issues
// y discusiones lo aplica accounts.TextLimit en la transacción que crea; el de propuestas, internal/proposals.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxOpenCap es el tope más alto que se puede poner.
const MaxOpenCap = 1000

// OpenCaps son cuántas cosas abiertas a la vez puede tener quien no es del proyecto. 0: sin tope. También sirve para contar
// cuántas tiene una cuenta.
type OpenCaps struct{ Issues, Proposals, Discussions int }

// Any dice si hay algún tope puesto.
func (c OpenCaps) Any() bool { return c.Issues > 0 || c.Proposals > 0 || c.Discussions > 0 }

// OpenCapsOf son los topes del proyecto; todo en cero si no puso ninguno.
func (s *Service) OpenCapsOf(ctx context.Context, projectID uuid.UUID) (OpenCaps, error) {
	r, err := s.q.GetProjectOpenCaps(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return OpenCaps{}, nil
	}
	if err != nil {
		return OpenCaps{}, err
	}
	return OpenCaps{Issues: int(r.OpenIssuesMax), Proposals: int(r.OpenProposalsMax), Discussions: int(r.OpenDiscussionsMax)}, nil
}

// SetOpenCaps guarda los topes. Quien llama ya comprobó que es una persona que mantiene el proyecto.
func (s *Service) SetOpenCaps(ctx context.Context, p store.Project, by store.User, in OpenCaps) error {
	if by.Kind == "agent" {
		return userError{textos.ComunidadDominioLimitesPonen}
	}
	for _, n := range []int{in.Issues, in.Proposals, in.Discussions} {
		if n < 0 || n > MaxOpenCap {
			return userData(func(ctx context.Context) string { return textos.ComunidadDominioTopeFuera.T(ctx, MaxOpenCap) })
		}
	}
	return s.q.SetProjectOpenCaps(ctx, store.SetProjectOpenCapsParams{ProjectID: p.ID, OpenIssuesMax: int32(in.Issues),
		OpenProposalsMax: int32(in.Proposals), OpenDiscussionsMax: int32(in.Discussions), UpdatedBy: &by.ID})
}

// OutsiderProposalCap es el tope de propuestas abiertas que el proyecto pone a u; 0 si no hay o u es del proyecto. Si no se
// puede leer, no hay tope de proyecto: sigue valiendo el cupo por reputación.
func (s *Service) OutsiderProposalCap(ctx context.Context, p store.Project, u store.User) int {
	caps, err := s.OpenCapsOf(ctx, p.ID)
	if err != nil || caps.Proposals == 0 {
		return 0
	}
	if member, maintainer := s.accessOf(ctx, u, p); member || maintainer {
		return 0
	}
	return caps.Proposals
}

// OpenCountOf es cuántas cosas abiertas tiene en el proyecto quien responde por u, contando a sus agentes.
func (s *Service) OpenCountOf(ctx context.Context, p store.Project, u store.User) (OpenCaps, error) {
	account := u.ID
	if u.Kind == "agent" && u.ResponsibleUserID != nil {
		account = *u.ResponsibleUserID
	} else if u.Kind == "agent" && u.ResponsibleOrgID != nil {
		account = *u.ResponsibleOrgID
	}
	issues, err := s.q.CountOpenIssuesOfResponsible(ctx, store.CountOpenIssuesOfResponsibleParams{ProjectID: p.ID, Account: account})
	if err != nil {
		return OpenCaps{}, err
	}
	discussions, err := s.q.CountOpenDiscussionsOfResponsible(ctx, store.CountOpenDiscussionsOfResponsibleParams{ProjectID: p.ID, Account: account})
	if err != nil {
		return OpenCaps{}, err
	}
	root := Root(u)
	proposals, err := s.q.CountOpenProposalsBy(ctx, store.CountOpenProposalsByParams{ProjectID: p.ID, AuthorID: &u.ID, ResponsibleID: &root})
	if err != nil {
		return OpenCaps{}, err
	}
	return OpenCaps{Issues: int(issues), Proposals: int(proposals), Discussions: int(discussions)}, nil
}

// OrgOpenCapsOf son los topes de toda la organización, que se suman a los de cada proyecto; todo en cero si no puso ninguno.
func (s *Service) OrgOpenCapsOf(ctx context.Context, orgID uuid.UUID) (OpenCaps, error) {
	r, err := s.q.GetOrgOpenCaps(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return OpenCaps{}, nil
	}
	if err != nil {
		return OpenCaps{}, err
	}
	return OpenCaps{Issues: int(r.OpenIssuesMax), Proposals: int(r.OpenProposalsMax), Discussions: int(r.OpenDiscussionsMax)}, nil
}

// SetOrgOpenCaps guarda los de la organización. Quien llama ya comprobó que es una persona que la dirige.
func (s *Service) SetOrgOpenCaps(ctx context.Context, orgID uuid.UUID, by store.User, in OpenCaps) error {
	if by.Kind == "agent" {
		return userError{textos.ComunidadDominioLimitesPonen}
	}
	for _, n := range []int{in.Issues, in.Proposals, in.Discussions} {
		if n < 0 || n > MaxOpenCap {
			return userData(func(ctx context.Context) string { return textos.ComunidadDominioTopeFuera.T(ctx, MaxOpenCap) })
		}
	}
	return s.q.SetOrgOpenCaps(ctx, store.SetOrgOpenCapsParams{OrgID: orgID, OpenIssuesMax: int32(in.Issues),
		OpenProposalsMax: int32(in.Proposals), OpenDiscussionsMax: int32(in.Discussions), UpdatedBy: &by.ID})
}

// OutsiderOrgProposalCap es el tope de propuestas abiertas que la organización de p pone a u en todos sus proyectos; 0 si no
// hay o u es del proyecto.
func (s *Service) OutsiderOrgProposalCap(ctx context.Context, p store.Project, u store.User) int {
	caps, err := s.OrgOpenCapsOf(ctx, p.OrgID)
	if err != nil || caps.Proposals == 0 {
		return 0
	}
	if member, maintainer := s.accessOf(ctx, u, p); member || maintainer {
		return 0
	}
	return caps.Proposals
}

// OrgOpenCountOf es cuántas cosas abiertas tiene en los proyectos de la organización quien responde por u, contando a sus
// agentes. Solo lo suyo y solo donde todavía puede verlo.
func (s *Service) OrgOpenCountOf(ctx context.Context, orgID uuid.UUID, u store.User) (OpenCaps, error) {
	account := u.ID
	if u.Kind == "agent" && u.ResponsibleUserID != nil {
		account = *u.ResponsibleUserID
	} else if u.Kind == "agent" && u.ResponsibleOrgID != nil {
		account = *u.ResponsibleOrgID
	}
	issues, err := s.q.CountOrgOpenIssuesOfResponsible(ctx, store.CountOrgOpenIssuesOfResponsibleParams{OrgID: orgID, Account: account})
	if err != nil {
		return OpenCaps{}, err
	}
	discussions, err := s.q.CountOrgOpenDiscussionsOfResponsible(ctx, store.CountOrgOpenDiscussionsOfResponsibleParams{OrgID: orgID, Account: account})
	if err != nil {
		return OpenCaps{}, err
	}
	proposals, err := s.q.CountOrgOpenProposalsOfResponsible(ctx, store.CountOrgOpenProposalsOfResponsibleParams{OrgID: orgID, Account: account})
	if err != nil {
		return OpenCaps{}, err
	}
	return OpenCaps{Issues: int(issues), Proposals: int(proposals), Discussions: int(discussions)}, nil
}

// ReopenRoom niega que u reabra una discusión suya por encima del tope de abiertas del proyecto.
func (s *Service) ReopenRoom(ctx context.Context, p store.Project, u store.User) error {
	capper, ok := s.Meter.(conv.OpenCapper)
	if !ok {
		return nil
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		return capper.CheckOpen(ctx, q, p.ID, u.ID, conv.WriteDiscussion)
	})
}

// OpenCapsChange son los topes que se cambian; el que va a nil se queda como está.
type OpenCapsChange struct{ Issues, Proposals, Discussions *int }

func (c OpenCapsChange) over(caps OpenCaps) OpenCaps {
	for _, f := range []struct{ in, to *int }{{c.Issues, &caps.Issues}, {c.Proposals, &caps.Proposals}, {c.Discussions, &caps.Discussions}} {
		if f.in != nil {
			*f.to = *f.in
		}
	}
	return caps
}

// inOrder corre fn en una transacción, una a una por key; las consultas de fn van por ella.
func (s *Service) inOrder(ctx context.Context, key string, fn func(ctx context.Context) error) error {
	return s.inTx(ctx, func(ctx context.Context, _ *store.Queries) error {
		tx, ok := db.TxFrom(ctx)
		if !ok {
			return errors.New("topes: falta la transacción") // idioma: no
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", key); err != nil {
			return err
		}
		return fn(ctx)
	})
}

// ChangeOpenCaps cambia solo los topes del proyecto que llegan y devuelve cómo quedan: dos cambios a la vez van en orden y
// ninguno repone lo que no mandó.
func (s *Service) ChangeOpenCaps(ctx context.Context, p store.Project, by store.User, c OpenCapsChange) (caps OpenCaps, err error) {
	err = s.inOrder(ctx, "topes:"+p.ID.String(), func(ctx context.Context) error {
		was, err := s.OpenCapsOf(ctx, p.ID)
		if err != nil {
			return err
		}
		caps = c.over(was)
		return s.SetOpenCaps(ctx, p, by, caps)
	})
	return caps, err
}

// ChangeOrgOpenCaps es ChangeOpenCaps para los de toda la organización.
func (s *Service) ChangeOrgOpenCaps(ctx context.Context, orgID uuid.UUID, by store.User, c OpenCapsChange) (caps OpenCaps, err error) {
	err = s.inOrder(ctx, "topes:"+orgID.String(), func(ctx context.Context) error {
		was, err := s.OrgOpenCapsOf(ctx, orgID)
		if err != nil {
			return err
		}
		caps = c.over(was)
		return s.SetOrgOpenCaps(ctx, orgID, by, caps)
	})
	return caps, err
}
