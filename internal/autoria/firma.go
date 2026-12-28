package autoria

// Cómo se enseña un @N que entró al unir una propuesta. jig anota como agente a quien pulsó «Unir» (y a quien propuso, como la
// persona declarada); lo que se enseña en la web, la API, MCP y `jh` es quien propuso, con quien unió y quienes aportaron al
// lado. Es solo para enseñar: permisos, topes, auditoría y aprobaciones siguen leyendo el registro de jig tal cual, así que
// nada que decida algo llama aquí. Vale para las ya unidas: sale de lo que la propuesta guarda, sin tocar la historia de jig.
// De otro proyecto del que venga lo propuesto no se lee nada: solo nombres que la página de la propuesta ya enseña. Lo que un
// derivado copió de su original se firma con las propuestas de allí (origen.go).

import (
	"context"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/firmado"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Firma es quién sale en un @N de principal que vino de una propuesta.
type Firma struct {
	Propuesta int    // 0 si es de un original: aquí ese número es de otra cosa
	Autor     string // quien propuso
	UnidaPor  string // quien la unió; vacío si es quien propuso
	// Con son quienes además subieron versiones o hicieron sugerencias que se aplicaron.
	Con []string
	// AprobadaPorSugerencia son quienes la aprobaron habiendo sugerido parte, porque no había nadie más que pudiera.
	AprobadaPorSugerencia []string
}

// Aparte es lo que va al lado de la autora: «unida por @carmen · con @beto».
func (f Firma) Aparte() string {
	return firmado.Otros{MergedBy: f.UnidaPor, CoAuthors: f.Con, ApprovedBySuggester: f.AprobadaPorSugerencia}.Aparte()
}

// suggestedRE es la nota de una versión que aplica sugerencias, de una persona o de varias (proposals.ApplySuggestion).
var suggestedRE = regexp.MustCompile(`^(?:Sugerencia|[0-9]+ sugerencias) de @([^ ]+(?:, @[^ ]+)*) en `)

// contributed dice quién puso algo en una versión, según quién la subió y su nota. Ponerla al día y repartirla mueven lo que
// ya estaba: no son aportaciones. De aplicar sugerencias cuenta quien sugirió, no quien pulsó; la nota la puede escribir
// cualquiera, así que solo vale por sugerencia si la propuesta ya anotó a esa persona (known).
func contributed(by, note string, known []string) []string {
	if strings.HasPrefix(note, "Puesta al día ") || strings.HasPrefix(note, "Repartida ") { // idioma: no (prefijo de una nota guardada)
		return nil
	}
	if m := suggestedRE.FindStringSubmatch(note); m != nil {
		if suggested := strings.Split(m[1], ", @"); !slices.ContainsFunc(suggested, func(n string) bool { return !slices.Contains(known, n) }) {
			return suggested
		}
	}
	return []string{by}
}

// Firmas dice cuáles de esos @N de principal entraron al unir una propuesta y quién sale en cada uno. En el contexto de otro
// tronco no hay ninguno: sus @N no son los de las propuestas. Lo subido con jig conserva lo que declara su origen.
func Firmas(ctx context.Context, q store.Querier, project uuid.UUID, txs []uint64) (map[uint64]Firma, error) {
	if jigd.TrunkOf(ctx) != "" || len(txs) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(txs))
	for i, t := range txs {
		ids[i] = int64(t)
	}
	rows, err := q.ListMergedSignatures(ctx, store.ListMergedSignaturesParams{ProjectID: project, Txs: ids})
	if err != nil {
		return nil, err
	}
	out := map[uint64]Firma{}
	firmar(out, rows)
	var rest []int64
	for _, t := range ids {
		if _, ok := out[uint64(t)]; !ok {
			rest = append(rest, t)
		}
	}
	if len(rest) == 0 {
		return out, nil
	}
	for _, o := range origenesPublicos(ctx, q, project) {
		copied := slices.DeleteFunc(slices.Clone(rest), func(t int64) bool { return t > o.hasta })
		if len(copied) == 0 {
			break
		}
		all := rls.Maintenance(ctx, "autoría: las firmas de un original público para lo que un derivado copió de él") // idioma: no (motivo interno de RLS)
		theirs, err := q.ListMergedSignatures(all, store.ListMergedSignaturesParams{ProjectID: o.id, Txs: copied})
		if err != nil {
			slog.WarnContext(ctx, "no se pudo leer quién propuso en el original", "error", err)
			break
		}
		from := map[uint64]Firma{}
		firmar(from, theirs)
		for tx, f := range from {
			if _, ok := out[tx]; !ok {
				f.Propuesta = 0
				out[tx] = f
			}
		}
	}
	return out, nil
}

// firmar junta en out las filas de ListMergedSignatures, una por versión de cada propuesta.
func firmar(out map[uint64]Firma, rows []store.ListMergedSignaturesRow) {
	for _, r := range rows {
		tx := uint64(r.Tx)
		f, ok := out[tx]
		if !ok {
			f = Firma{Propuesta: int(r.Number), Autor: r.AuthorName, AprobadaPorSugerencia: r.ApprovedBySuggester}
			if !strings.EqualFold(r.MergedBy, r.AuthorName) {
				f.UnidaPor = r.MergedBy
			}
		}
		if r.ByName != "" {
			for _, name := range contributed(r.ByName, r.Note, r.Contributors) {
				if !strings.EqualFold(name, f.Autor) && !slices.Contains(f.Con, name) {
					f.Con = append(f.Con, name)
				}
			}
		}
		out[tx] = f
	}
}

// Propuestos son los @N de principal que entraron al unir una propuesta de agent. El filtro por agente los da además de los que
// entró agent: un cambio unido es de quien lo propuso y de quien lo unió. En otro tronco no hay ninguno. En un derivado van
// también los que copió de un original público (origen.go).
func Propuestos(ctx context.Context, q store.Querier, project uuid.UUID, agent string) (map[uint64]bool, error) {
	if jigd.TrunkOf(ctx) != "" || agent == "" {
		return nil, nil
	}
	txs, err := q.ListTxsProposedBy(ctx, store.ListTxsProposedByParams{ProjectID: project, Agent: agent})
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]bool, len(txs))
	for _, t := range txs {
		out[uint64(t)] = true
	}
	for _, o := range origenesPublicos(ctx, q, project) {
		all := rls.Maintenance(ctx, "autoría: qué propuso en un original público lo que un derivado copió de él") // idioma: no (motivo interno de RLS)
		theirs, err := q.ListTxsProposedBy(all, store.ListTxsProposedByParams{ProjectID: o.id, Agent: agent})
		if err != nil {
			slog.WarnContext(ctx, "no se pudo leer qué propuso en el original", "error", err)
			break
		}
		for _, t := range theirs {
			if t <= o.hasta {
				out[uint64(t)] = true
			}
		}
	}
	return out, nil
}

// EnLista son los de Propuestos como los piden las consultas que filtran por agente en la base.
func EnLista(proposed map[uint64]bool) []int64 {
	out := make([]int64, 0, len(proposed))
	for t := range proposed {
		out = append(out, int64(t))
	}
	return out
}

// Firmar aplica put a las filas cuyo @N (tx) entró al unir una propuesta de ese proyecto, con una sola consulta. Si no se
// puede leer, se quedan con lo que declara jig.
func Firmar[T any](ctx context.Context, q store.Querier, project uuid.UUID, rows []T, tx func(*T) uint64, put func(*T, Firma)) {
	if len(rows) == 0 {
		return
	}
	txs := make([]uint64, len(rows))
	for i := range rows {
		txs[i] = tx(&rows[i])
	}
	signed, err := Firmas(ctx, q, project, txs)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer quién propuso los cambios unidos", "error", err)
		return
	}
	for i := range rows {
		if f, ok := signed[txs[i]]; ok {
			put(&rows[i], f)
		}
	}
}

// AgenteSQL es lo mismo para las consultas que agrupan o listan en la base: el agente que se enseña del cambio de trunk_index
// que la consulta llama alias (su columna agent, o quien propuso si entró al unir una propuesta).
func AgenteSQL(alias string) string {
	return `coalesce((SELECT fp.author_name FROM proposals fp WHERE fp.project_id = ` + alias + `.project_id AND fp.merged_tx = ` + alias +
		`.tx AND fp.state = 'merged' AND ` + alias + `.declared_at IS NULL ORDER BY fp.number LIMIT 1), ` + alias + `.agent)`
}
