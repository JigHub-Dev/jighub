package historiaprueba

// Qué pruebas se rompieron al tocar un archivo o carpeta. jig no dice qué pruebas cubren un archivo; lo que sí guarda es a qué
// cambio atribuyó cada rotura, y eso cruzado con los archivos que tocó ese cambio es lo único que se enseña.

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
)

// Atribucion es un cambio al que jig atribuyó pruebas rotas.
type Atribucion struct {
	Tx uint64
	// RevertTx es la reversión; 0 si no se revirtió desde aquí.
	RevertTx      uint64
	Agent, Motive string
	Tests         []string
	At            time.Time
	// Revertido: el verificador lo deshizo. Si no, es el culpable probable de un incidente que no pudo revertir.
	Revertido bool
}

// PruebaRota es una prueba y los cambios de la ruta a los que se atribuyó, el más nuevo primero.
type PruebaRota struct {
	Test    string
	Cambios []uint64
	Ultima  time.Time
}

// Atribuciones son las que jig entrega: las reversiones con pruebas y los responsables de los incidentes, sin los descartados.
func Atribuciones(v jigd.VerifyFull) []Atribucion {
	var out []Atribucion
	seen := map[uint64]bool{}
	add := func(a Atribucion) {
		if a.Tx == 0 || len(a.Tests) == 0 || seen[a.Tx] {
			return
		}
		seen[a.Tx] = true
		out = append(out, a)
	}
	for _, rv := range v.Reverts { // una reversión a mano no trae pruebas
		add(Atribucion{Tx: rv.Tx, RevertTx: rv.RevertTx, Agent: rv.Agent, Motive: rv.Motive, Tests: rv.Tests, At: time.UnixMilli(rv.TimeMs).UTC(), Revertido: true})
	}
	culprit := func(in jigd.Incident) {
		if rs := in.Responsible; rs != nil {
			add(Atribucion{Tx: rs.Tx, Agent: rs.Agent, Motive: rs.Motive, Tests: in.Tests, At: time.UnixMilli(in.OpenedMs).UTC()})
		}
	}
	if v.Incident != nil {
		culprit(*v.Incident)
	}
	for _, in := range v.History {
		if in.Dismissed == nil {
			culprit(in.Incident)
		}
	}
	slices.SortStableFunc(out, func(a, b Atribucion) int { return b.At.Compare(a.At) })
	return out
}

// Rotas se queda con las atribuciones de los cambios que tocaron la ruta y las agrupa por prueba, las más repetidas primero.
func Rotas(todas []Atribucion, tocan []uint64) (cambios []Atribucion, pruebas []PruebaRota) {
	index := map[string]int{}
	for _, a := range todas {
		if !slices.Contains(tocan, a.Tx) {
			continue
		}
		cambios = append(cambios, a)
		for _, t := range a.Tests {
			i, ok := index[t]
			if !ok {
				i = len(pruebas)
				index[t] = i
				pruebas = append(pruebas, PruebaRota{Test: t})
			}
			if slices.Contains(pruebas[i].Cambios, a.Tx) {
				continue
			}
			pruebas[i].Cambios = append(pruebas[i].Cambios, a.Tx)
			if a.At.After(pruebas[i].Ultima) {
				pruebas[i].Ultima = a.At
			}
		}
	}
	slices.SortStableFunc(pruebas, func(a, b PruebaRota) int {
		return cmp.Or(cmp.Compare(len(b.Cambios), len(a.Cambios)), b.Ultima.Compare(a.Ultima), cmp.Compare(a.Test, b.Test))
	})
	return cambios, pruebas
}

// DB es lo que hace falta de la base.
type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Tocan dice cuáles de las atribuciones tocaron el archivo ruta o algo de la carpeta ruta, según el índice de rutas de
// principal. Quien llama ya comprobó que puede leer el proyecto, puso su organización en ctx y dejó el índice al día.
func Tocan(ctx context.Context, db DB, project uuid.UUID, ruta string, todas []Atribucion) ([]uint64, error) {
	if len(todas) == 0 {
		return nil, nil
	}
	txs := make([]int64, len(todas))
	for i, a := range todas {
		txs[i] = int64(a.Tx)
	}
	rows, err := db.Query(ctx, `SELECT DISTINCT tx FROM path_touch
		WHERE project_id = $1 AND tx = ANY($2) AND (path = $3 OR starts_with(path, $3 || '/'))`, project, txs, ruta)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	out := make([]uint64, len(found))
	for i, tx := range found {
		out[i] = uint64(tx)
	}
	return out, nil
}

// LimitesDeRuta es lo que hay que saber al leer esas pruebas.
func LimitesDeRuta() []string {
	return LimitesDeRutaIn(idioma.Con(context.Background(), string(idioma.ES)))
}

// LimitesDeRutaIn es LimitesDeRuta en el idioma de ctx.
func LimitesDeRutaIn(ctx context.Context) []string {
	return []string{textos.EntregaDRouteLimitTests.T(ctx), textos.EntregaDRouteLimitScope.T(ctx)}
}

// LimitesIn es h.Limites en el idioma de ctx, para la web.
func LimitesIn(ctx context.Context, h Historia) []string {
	var out []string
	if !h.Activa {
		out = append(out, textos.EntregaDLimitVerifyOff.T(ctx))
	}
	if h.Cuenta == nil {
		out = append(out, textos.EntregaDLimitNoCounts.T(ctx, JigDa))
	}
	if h.Rojas > h.Sabidas {
		out = append(out, textos.EntregaDLimitRedRuns.T(ctx, h.Rojas, h.Sabidas))
	}
	if h.Racha.Leidas < h.Racha.Guardadas && !h.Racha.HayVerde {
		out = append(out, textos.EntregaDLimitRead.T(ctx, h.Racha.Leidas, h.Racha.Guardadas))
	}
	return append(out, textos.EntregaDLimitTotals.T(ctx), textos.EntregaDLimitLast.T(ctx, JigDa))
}
