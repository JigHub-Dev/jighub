package trunks

// Entre dos troncos no hay orden de @N, pero sí un punto común: el más adelantado que está en la línea de los dos. Lo que cada
// línea tiene desde ahí son los cambios intermedios de una comparación entre troncos. La usan `compare` y la página de comparar.

import (
	"context"
	"slices"
	"strconv"
	"time"

	"jighub/internal/jigd"
)

// Point es un @N de un tronco, dicho siempre con su nombre (también `principal`).
type Point struct {
	Trunk string `json:"trunk"`
	Tx    uint64 `json:"tx"`
}

// Ref es el punto como se escribe entre troncos: `principal@7`, `v1@3`.
func (p Point) Ref() string { return p.Trunk + "@" + strconv.FormatUint(p.Tx, 10) }

// LineChange es un cambio que solo está en una de las dos líneas.
type LineChange struct {
	Trunk     string     `json:"trunk"`
	Tx        uint64     `json:"tx"`
	Kind      string     `json:"kind"`
	Reverts   uint64     `json:"reverts,omitempty"`
	Agent     string     `json:"agent"`
	Human     string     `json:"human,omitempty"`
	Motive    string     `json:"motive"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
	// SameAs es el cambio de la otra línea que es este mismo, llevado con `graft` en un sentido o en el otro.
	SameAs string `json:"same_as,omitempty"`
}

// Divergence es lo que cada lado tiene desde el punto común, del más nuevo al más viejo.
type Divergence struct {
	Base          Point        `json:"base"`
	OnlyTo        []LineChange `json:"only_to"`
	OnlyToTotal   int          `json:"only_to_total"`
	OnlyFrom      []LineChange `json:"only_from"`
	OnlyFromTotal int          `json:"only_from_total"`
}

type lineReader interface {
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
}

// lineage es la línea de un punto, de su tronco hacia principal: en cada tronco, hasta qué @N. nil si no llega a principal.
func lineage(byName map[string]Trunk, at Point) []Point {
	var out []Point
	for range len(byName) + 1 {
		out = append(out, at)
		if at.Trunk == Principal {
			return out
		}
		t, ok := byName[at.Trunk]
		if !ok || t.OriginTrunk == "" {
			return nil
		}
		at = Point{t.OriginTrunk, t.OriginTx}
	}
	return nil
}

// segment es lo de un tronco entre from (excluido) y to (incluido).
type segment struct {
	trunk    string
	from, to uint64
}

// fork separa dos líneas: el punto común y lo que cada una tiene desde él. El @1 de un tronco de versión es su nacimiento, no un
// cambio suyo.
func fork(a, b []Point) (base Point, onlyA, onlyB []segment, ok bool) {
	own := func(line []Point) (out []segment) {
		for _, p := range line {
			out = append(out, segment{p.Trunk, 1, p.Tx})
		}
		return out
	}
	for i, x := range a {
		for j, y := range b {
			if x.Trunk != y.Trunk {
				continue
			}
			base = Point{x.Trunk, min(x.Tx, y.Tx)}
			onlyA, onlyB = own(a[:i]), own(b[:j])
			if x.Tx > base.Tx {
				onlyA = append(onlyA, segment{x.Trunk, base.Tx, x.Tx})
			}
			if y.Tx > base.Tx {
				onlyB = append(onlyB, segment{y.Trunk, base.Tx, y.Tx})
			}
			return base, onlyA, onlyB, true
		}
	}
	return Point{}, nil, nil, false
}

// sameIn dice qué cambio de la otra línea (hasta dónde llega en cada tronco) es el mismo que (trunk, tx), por un `graft`.
func sameIn(list []Trunk, other map[string]uint64, trunk string, tx uint64) string {
	for _, t := range list {
		for _, g := range t.GraftsOut {
			last := max(g.FromTo, g.FromTx)
			if g.FromTrunk == trunk && g.FromTx <= tx && tx <= last {
				if upper, in := other[g.ToTrunk]; in && g.ToTx <= upper {
					return Point{g.ToTrunk, g.ToTx}.Ref()
				}
			}
			if g.ToTrunk == trunk && g.ToTx == tx {
				if upper, in := other[g.FromTrunk]; in && last <= upper {
					ref := Point{g.FromTrunk, g.FromTx}.Ref()
					if last > g.FromTx {
						ref += ".." + strconv.FormatUint(last, 10)
					}
					return ref
				}
			}
		}
	}
	return ""
}

// Diverge lee los cambios intermedios entre dos puntos de troncos distintos: como mucho limit de cada lado, los más nuevos de su
// tronco primero. nil si las dos líneas no se juntan (un tronco que jig ya no da). list son los troncos con sus injertos.
func Diverge(ctx context.Context, lg lineReader, project string, list []Trunk, from, to Point, limit int) (*Divergence, error) {
	byName := make(map[string]Trunk, len(list))
	for _, t := range list {
		byName[t.Name] = t
	}
	a, b := lineage(byName, from), lineage(byName, to)
	base, onlyFrom, onlyTo, ok := fork(a, b)
	if !ok {
		return nil, nil
	}
	read := func(segs []segment, otherLine []Point) ([]LineChange, int, error) {
		other := map[string]uint64{}
		for _, p := range otherLine {
			other[p.Trunk] = p.Tx
		}
		out, total := []LineChange{}, 0
		for _, seg := range segs {
			if seg.to <= seg.from {
				continue
			}
			n := int(seg.to - seg.from) // el tronco es lineal
			total += n
			want := min(n, limit-len(out))
			if want <= 0 {
				continue
			}
			first := seg.to - uint64(want) + 1
			res, err := lg.Log(jigd.WithTrunk(ctx, seg.trunk), project, first, seg.to, want)
			if err != nil {
				return nil, 0, err
			}
			recs := slices.Clone(res.Records)
			slices.SortFunc(recs, func(x, y jigd.Record) int { return int(int64(y.Tx) - int64(x.Tx)) })
			for _, rec := range recs {
				if rec.Tx < first || rec.Tx > seg.to {
					continue
				}
				c := LineChange{Trunk: seg.trunk, Tx: rec.Tx, Kind: rec.IndexKind(), Agent: rec.Agent, Motive: rec.ListedMotive(),
					SameAs: sameIn(list, other, seg.trunk, rec.Tx)}
				if rec.Kind.Of != nil {
					c.Reverts = *rec.Kind.Of
				}
				if rec.Human != nil {
					c.Human = *rec.Human
				}
				if rec.TimeUnixMs > 0 {
					at := rec.Time().UTC()
					c.CreatedAt = &at
				}
				out = append(out, c)
			}
		}
		return out, total, nil
	}
	d := &Divergence{Base: base}
	var err error
	if d.OnlyTo, d.OnlyToTotal, err = read(onlyTo, a); err != nil {
		return nil, err
	}
	if d.OnlyFrom, d.OnlyFromTotal, err = read(onlyFrom, b); err != nil {
		return nil, err
	}
	return d, nil
}
