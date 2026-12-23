package trunks

import (
	"cmp"
	"context"
	"slices"

	"jighub/internal/store"
)

// Missing deja de rows (los @N de principal posteriores a origin) los que faltan en el tronco name. Un cambio, sus reversiones y
// las vueltas a ponerlo se miran juntos: si el tronco lo tiene y en principal sigue en pie, o no lo tiene y en principal está
// revertido, no le falta ninguno; si no, le falta el más nuevo en pie que se le pueda llevar. Si está o no lo dice Chain.In. Lo
// usan `changes?missing_in` y la página del tronco.
func (c *Chain) Missing(ctx context.Context, name string, rows []store.TrunkIndex, origin uint64) ([]int64, error) {
	asc := slices.SortedFunc(slices.Values(rows), func(a, b store.TrunkIndex) int { return cmp.Compare(a.Tx, b.Tx) })
	reverted := func(r store.TrunkIndex) bool { return r.Kind == "revert" && r.OfTx != nil }
	// dead son los @N revertidos hoy en principal: una reversión revertida no cuenta.
	dead := map[int64]bool{}
	for _, r := range slices.Backward(asc) {
		if !dead[r.Tx] && reverted(r) {
			dead[*r.OfTx] = true
		}
	}
	// Cada reversión posterior a origin va con lo que revierte; los de cada grupo que siguen en pie, del más viejo al más nuevo.
	root, live, of := map[int64]int64{}, map[int64][]int64{}, map[int64]int64{}
	var roots []int64
	for _, r := range asc {
		g := r.Tx
		if reverted(r) && uint64(*r.OfTx) > origin {
			g, of[r.Tx] = *r.OfTx, *r.OfTx
			if first, ok := root[g]; ok {
				g = first
			}
		}
		root[r.Tx] = g
		if _, ok := live[g]; !ok {
			roots, live[g] = append(roots, g), nil
		}
		if !dead[r.Tx] {
			live[g] = append(live[g], r.Tx)
		}
	}
	has := func(tx int64) (bool, error) {
		p, err := c.In(ctx, name, uint64(tx))
		return p.Has(), err
	}
	pick := map[int64]bool{}
	for _, g := range roots {
		in, err := has(g)
		if err != nil {
			return nil, err
		}
		if in == !dead[g] || len(live[g]) == 0 {
			continue
		}
		tx := live[g][len(live[g])-1]
		// Una reversión de algo que el tronco no recibió no le sirve: se le lleva la primera en pie.
		if y, ok := of[tx]; ok && y != g {
			got, err := has(y)
			if err != nil {
				return nil, err
			}
			if !got {
				tx = live[g][0]
			}
		}
		pick[tx] = true
	}
	missing := []int64{}
	for _, r := range rows {
		if pick[r.Tx] {
			missing = append(missing, r.Tx)
		}
	}
	return missing, nil
}
