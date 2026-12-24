package review

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// memoQ recuerda, durante una sola petición, las lecturas con las que se atribuye un cambio: dependen de los nombres del cambio,
// no de la persona por la que se pregunta, y se repetirían por cada una de la lista de revisores.
type memoQ struct {
	store.Querier
	seen map[string]memoRead
}

type memoRead struct {
	v   any
	err error
}

func newMemoQ(q store.Querier) *memoQ { return &memoQ{Querier: q, seen: map[string]memoRead{}} }

func remember[T any](m *memoQ, name string, arg any, read func() (T, error)) (T, error) {
	key, err := json.Marshal(arg) // por valor: algunos parámetros llevan punteros o listas
	if err != nil {
		return read()
	}
	k := name + string(key)
	r, ok := m.seen[k]
	if !ok {
		v, err := read()
		r = memoRead{v, err}
		m.seen[k] = r
	}
	v, _ := r.v.(T)
	return v, r.err
}

func (m *memoQ) GetTrunkRecord(ctx context.Context, a store.GetTrunkRecordParams) (store.TrunkIndex, error) {
	return remember(m, "rec", a, func() (store.TrunkIndex, error) { return m.Querier.GetTrunkRecord(ctx, a) })
}

func (m *memoQ) GetUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	return remember(m, "user", id, func() (store.User, error) { return m.Querier.GetUser(ctx, id) })
}

func (m *memoQ) GetUserByHandleLower(ctx context.Context, h string) (store.User, error) {
	return remember(m, "handle", h, func() (store.User, error) { return m.Querier.GetUserByHandleLower(ctx, h) })
}

func (m *memoQ) GetUserByFormerHandle(ctx context.Context, h string) (store.User, error) {
	return remember(m, "former", h, func() (store.User, error) { return m.Querier.GetUserByFormerHandle(ctx, h) })
}

func (m *memoQ) ListDeletedUsersByHandle(ctx context.Context, h string) ([]store.User, error) {
	return remember(m, "deleted", h, func() ([]store.User, error) { return m.Querier.ListDeletedUsersByHandle(ctx, h) })
}

func (m *memoQ) LinkedAccountForName(ctx context.Context, a store.LinkedAccountForNameParams) (uuid.UUID, error) {
	return remember(m, "link", a, func() (uuid.UUID, error) { return m.Querier.LinkedAccountForName(ctx, a) })
}

// recordarVinculos trae en una consulta los vínculos de los carriles sin cuenta de people: LinkedAccountForName contesta después
// sin preguntar, también «sin vínculo». El nombre es el que pregunta autoria.CuentaDeNombre (la sesión, en minúsculas); si no
// coincidiera, solo se volvería a consultar.
func (m *memoQ) recordarVinculos(ctx context.Context, org uuid.UUID, people []Person) error {
	var names []string
	for _, c := range people {
		if c.UserID == nil {
			root, _, _ := strings.Cut(c.Name, "/")
			names = append(names, strings.ToLower(root))
		}
	}
	if len(names) == 0 {
		return nil
	}
	rows, err := m.Querier.ListNameLinksByName(ctx, store.ListNameLinksByNameParams{OrgID: org, Names: names})
	if err != nil {
		return err
	}
	linked := make(map[string]uuid.UUID, len(rows))
	for _, r := range rows {
		linked[r.Name] = r.UserID
	}
	for _, name := range names {
		remember(m, "link", store.LinkedAccountForNameParams{OrgID: org, Agent: name}, func() (uuid.UUID, error) {
			if id, ok := linked[name]; ok {
				return id, nil
			}
			return uuid.Nil, pgx.ErrNoRows
		})
	}
	return nil
}

func (m *memoQ) ListAgentLaunchers(ctx context.Context, a store.ListAgentLaunchersParams) ([]uuid.UUID, error) {
	return remember(m, "launchers", a, func() ([]uuid.UUID, error) { return m.Querier.ListAgentLaunchers(ctx, a) })
}

func (m *memoQ) FirstLaneLand(ctx context.Context, a store.FirstLaneLandParams) (pgtype.Timestamptz, error) {
	return remember(m, "first", a, func() (pgtype.Timestamptz, error) { return m.Querier.FirstLaneLand(ctx, a) })
}

func (m *memoQ) AccountBacksLaneName(ctx context.Context, a store.AccountBacksLaneNameParams) (bool, error) {
	return remember(m, "backs", a, func() (bool, error) { return m.Querier.AccountBacksLaneName(ctx, a) })
}

func (m *memoQ) ListMergedProposalContributors(ctx context.Context, a store.ListMergedProposalContributorsParams) ([]store.ListMergedProposalContributorsRow, error) {
	return remember(m, "merged", a, func() ([]store.ListMergedProposalContributorsRow, error) {
		return m.Querier.ListMergedProposalContributors(ctx, a)
	})
}

func (m *memoQ) ListProposalContributors(ctx context.Context, a store.ListProposalContributorsParams) ([]store.ListProposalContributorsRow, error) {
	return remember(m, "named", a, func() ([]store.ListProposalContributorsRow, error) { return m.Querier.ListProposalContributors(ctx, a) })
}

func (m *memoQ) ListUpstreamContributorsByTx(ctx context.Context, a store.ListUpstreamContributorsByTxParams) ([][]string, error) {
	return remember(m, "pulled", a, func() ([][]string, error) { return m.Querier.ListUpstreamContributorsByTx(ctx, a) })
}

func (m *memoQ) ListChangeAuthorIDs(ctx context.Context, a store.ListChangeAuthorIDsParams) ([]store.ListChangeAuthorIDsRow, error) {
	return remember(m, "authors", a, func() ([]store.ListChangeAuthorIDsRow, error) { return m.Querier.ListChangeAuthorIDs(ctx, a) })
}

func (m *memoQ) GetChangeAuthorship(ctx context.Context, a store.GetChangeAuthorshipParams) (store.ChangeAuthorship, error) {
	return remember(m, "authorship", a, func() (store.ChangeAuthorship, error) { return m.Querier.GetChangeAuthorship(ctx, a) })
}
