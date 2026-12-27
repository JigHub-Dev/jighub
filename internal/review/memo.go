package review

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/db"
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

// recordarVinculos trae en una consulta los vínculos de esos nombres de jig: LinkedAccountForName contesta después sin
// preguntar, también «sin vínculo». El nombre es el que pregunta autoria.CuentaDeNombre (la sesión, en minúsculas); si no
// coincidiera, solo se volvería a consultar. Devuelve las cuentas vinculadas.
func (m *memoQ) recordarVinculos(ctx context.Context, org uuid.UUID, written []string) ([]uuid.UUID, error) {
	var names []string
	for _, w := range written {
		if root, _, _ := strings.Cut(w, "/"); root != "" {
			names = append(names, strings.ToLower(root))
		}
	}
	slices.Sort(names)
	if names = slices.Compact(names); len(names) == 0 {
		return nil, nil
	}
	rows, err := m.Querier.ListNameLinksByName(ctx, store.ListNameLinksByNameParams{OrgID: org, Names: names})
	if err != nil {
		return nil, err
	}
	var accounts []uuid.UUID
	linked := make(map[string]uuid.UUID, len(rows))
	for _, r := range rows {
		linked[r.Name] = r.UserID
		if !slices.Contains(accounts, r.UserID) {
			accounts = append(accounts, r.UserID)
		}
	}
	for _, name := range names {
		remember(m, "link", store.LinkedAccountForNameParams{OrgID: org, Agent: name}, func() (uuid.UUID, error) {
			if id, ok := linked[name]; ok {
				return id, nil
			}
			return uuid.Nil, pgx.ErrNoRows
		})
	}
	return accounts, nil
}

// recordarCuentas trae, con tres consultas en una ida, las cuentas que se llaman o se llamaron como esos nombres y sus
// sesiones: lo que approvals pregunta nombre a nombre (antes.User y las borradas). Contesta lo mismo que cada consulta suelta.
func (m *memoQ) recordarCuentas(ctx context.Context, written []string) error {
	_, err := m.cuentas(ctx, written)
	return err
}

// cuentas es recordarCuentas y devuelve además quién se llamaba antes como alguno de esos nombres, se llame alguien así ahora
// o no: Candidates lo pregunta de los mismos.
func (m *memoQ) cuentas(ctx context.Context, written []string) ([]store.UsersByFormerHandlesRow, error) {
	var names, lower []string // como se preguntan, y en minúsculas, que es como se guardan
	for _, w := range written {
		root, _, _ := strings.Cut(w, "/")
		for _, n := range []string{w, root} {
			if n != "" && !slices.Contains(names, n) {
				names, lower = append(names, n), append(lower, strings.ToLower(n))
			}
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	var now []store.User
	var former []store.UsersByFormerHandlesRow
	var rows []store.ListDeletedUsersByHandlesRow
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) { now, err = m.Querier.UsersByHandles(ctx, lower); return err },
		func(ctx context.Context) (err error) {
			former, err = m.Querier.UsersByFormerHandles(ctx, lower)
			return err
		},
		func(ctx context.Context) (err error) {
			rows, err = m.Querier.ListDeletedUsersByHandles(ctx, lower)
			return err
		},
	); err != nil {
		return nil, err
	}
	byHandle := make(map[string]store.User, len(now))
	for _, u := range now {
		byHandle[u.Handle] = u
	}
	var rest []string
	for i, n := range names {
		u, ok := byHandle[lower[i]]
		remember(m, "handle", n, func() (store.User, error) {
			if ok {
				return u, nil
			}
			return store.User{}, pgx.ErrNoRows
		})
		if !ok {
			rest = append(rest, lower[i])
		}
	}
	if len(rest) == 0 {
		return former, nil
	}
	byFormer := make(map[string]store.User, len(former))
	for _, f := range former {
		byFormer[f.Written] = f.User
	}
	var gone []string // nadie se llama ni se llamó así: puede ser de una cuenta borrada
	for _, n := range rest {
		u, ok := byFormer[n]
		remember(m, "former", n, func() (store.User, error) {
			if ok {
				return u, nil
			}
			return store.User{}, pgx.ErrNoRows
		})
		if !ok {
			gone = append(gone, n)
		}
	}
	deleted := map[string][]store.User{}
	for _, r := range rows {
		deleted[r.Written] = append(deleted[r.Written], r.User)
	}
	for i, n := range names {
		if _, ok := byHandle[lower[i]]; !ok && slices.Contains(gone, lower[i]) {
			remember(m, "deleted", n, func() ([]store.User, error) { return deleted[lower[i]], nil })
		}
	}
	return former, nil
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
