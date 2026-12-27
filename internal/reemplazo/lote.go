package reemplazo

// El mismo reemplazo en varios proyectos de una organización (docs/diseno/CAMBIOS-EN-LOTE.md): una propuesta por proyecto y el
// estado de todas. Aquí están los topes, el recorrido y lo que se guarda; quién puede y cómo se propone en cada proyecto lo pone
// quien llama (la API con su propia ruta de un proyecto, la web con las puertas de la web).

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

const (
	// MaxBatchProjects son los proyectos de un lote; MaxBatchFiles, los archivos que suman sus propuestas. Los bytes de cada
	// propuesta son los de cualquier envío.
	MaxBatchProjects = 20
	MaxBatchFiles    = 1000
	// batchBudget es cuánto se trabaja en una petición: pasado, no se empieza otro proyecto.
	batchBudget = 20 * time.Second
	maxDetail   = 500
	maxRows     = 1000
)

// Estados de un proyecto dentro de un lote.
const (
	StateProposed = "proposed" // tiene su propuesta
	StateEmpty    = "empty"    // no había nada que reemplazar
	StateFailed   = "failed"   // Detail dice por qué
	StatePending  = "pending"  // no dio tiempo: se repite la petición con la misma clave
)

const (
	pendingTime = "No dio tiempo en esta petición: repítela con la misma clave." // idioma: no: se guarda; Dicho lo traduce
	// OverBatchCap es por qué un proyecto no cabe en lo que queda del lote.
	OverBatchCap      = "No cabe en los archivos que admite un lote: hazlo en otro lote." // idioma: no: se guarda; Dicho lo traduce
	overBatchProjects = "El lote ya tiene el máximo de proyectos: hazlo en otro lote."    // idioma: no: se guarda; Dicho lo traduce
)

// Item es un proyecto de un lote.
type Item struct {
	Project  uuid.UUID
	Slug     string
	State    string
	Proposal int
	BaseTx   uint64
	Files    int
	Detail   string
}

// Target es un proyecto en el que se pide el reemplazo, con el @N que se vio (0: la punta).
type Target struct {
	Project uuid.UUID
	Slug    string
	BaseTx  uint64
}

// BatchID es el lote de quien pide con esa clave para ese reemplazo: nadie más puede añadirle proyectos, aunque sepa el
// identificador, y la misma clave con otro texto es otro lote (no se contesta «ya propuesto» por lo que se propuso con otro).
func BatchID(org, actor uuid.UUID, key string, o Options) uuid.UUID {
	what, _ := json.Marshal([]any{key, o.Find, o.With, o.Mode, o.IgnoreCase, o.Word, append([]string{}, o.Paths...), append([]string{}, o.Exclude...)})
	return uuid.NewSHA1(org, append(actor[:], what...))
}

// running son los lotes que este proceso está trabajando: dos peticiones a la vez con la misma clave abrirían dos propuestas en
// cada proyecto.
var running sync.Map

// Claim toma el lote mientras se trabaja en él; falso: ya lo tiene otra petición.
func Claim(batch uuid.UUID) (release func(), ok bool) {
	if _, busy := running.LoadOrStore(batch, struct{}{}); busy {
		return nil, false
	}
	return func() { running.Delete(batch) }, true
}

// RunBatch recorre los proyectos en orden. before es lo que el lote ya tenía: lo propuesto no se repite. apply propone en uno, con
// room archivos como mucho (lo que queda del lote); con stop, no tiene sentido seguir ahora (cupo agotado) y el resto queda
// pendiente. save guarda cada resultado nuevo. El lote no pasa de MaxBatchProjects proyectos aunque se repita con otros.
func RunBatch(ctx context.Context, targets []Target, before []Item, apply func(ctx context.Context, t Target, room int) (it Item, stop bool), save func(context.Context, Item) error) ([]Item, error) {
	done := map[uuid.UUID]Item{}
	files := 0
	for _, it := range before {
		done[it.Project] = it
		if it.State == StateProposed {
			files += it.Files
		}
	}
	start, stopped := time.Now(), false
	projects := len(done)
	out := make([]Item, 0, len(targets))
	for _, t := range targets {
		old, known := done[t.Project]
		if known && old.State == StateProposed {
			old.Slug = t.Slug
			out = append(out, old)
			continue
		}
		if !known {
			if projects >= MaxBatchProjects { // no se anota: el lote no crece
				out = append(out, Item{Project: t.Project, Slug: t.Slug, State: StateFailed, Detail: overBatchProjects})
				continue
			}
			projects++
		}
		var it Item
		switch {
		case files >= MaxBatchFiles:
			it = Item{State: StateFailed, Detail: OverBatchCap}
		case stopped || ctx.Err() != nil || time.Since(start) > batchBudget:
			it = Item{State: StatePending, Detail: pendingTime}
		default:
			var stop bool
			it, stop = apply(ctx, t, MaxBatchFiles-files)
			stopped = stopped || stop
		}
		it.Project, it.Slug = t.Project, t.Slug
		if it.State == StateProposed {
			files += it.Files
		}
		if r := []rune(it.Detail); len(r) > maxDetail {
			it.Detail = string(r[:maxDetail])
		}
		// La propuesta ya existe: se anota aunque quien pidió haya colgado.
		if err := save(context.WithoutCancel(ctx), it); err != nil {
			return out, err
		}
		out = append(out, it)
	}
	return out, nil
}

// BatchDB es lo que se usa de la base.
type BatchDB interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// SaveItem anota cómo quedó un proyecto del lote.
func SaveItem(ctx context.Context, db BatchDB, batch uuid.UUID, title string, it Item) error {
	title = strings.Join(strings.Fields(title), " ") // como el de la propuesta: así «eliminar para siempre» lo encuentra
	_, err := db.Exec(ctx, `INSERT INTO replace_batch_items (batch_id, project_id, title, state, proposal, base_tx, files, detail)
		VALUES ($1, $2, $3, $4, NULLIF($5::integer, 0), $6, $7, $8)
		ON CONFLICT (batch_id, project_id) DO UPDATE SET state = excluded.state, proposal = excluded.proposal, base_tx = excluded.base_tx,
			files = excluded.files, detail = excluded.detail, updated_at = now()
		WHERE replace_batch_items.state <> 'proposed' OR excluded.state = 'proposed'`,
		batch, it.Project, title, it.State, it.Proposal, int64(it.BaseTx), it.Files, it.Detail)
	return err
}

// Row es un proyecto de un lote como se lee: con su propuesta de ahora. Quien la enseña comprueba antes que se puede leer el
// proyecto y, si la fila no tiene propuesta (ProposalState ""), que se puede escribir en él: lo que no llegó a proponerse, su
// motivo y el título del lote pueden venir de un reemplazo pensado para un proyecto privado.
type Row struct {
	Item
	Batch         uuid.UUID
	Title         string
	Created       time.Time
	ProposalState string // open | merged | closed; "" sin propuesta
}

const batchRows = `SELECT i.batch_id, i.title, i.created_at, i.project_id, p.slug, i.state, COALESCE(i.proposal, 0), i.base_tx, i.files,
	i.detail, COALESCE(pr.state, '')
	FROM replace_batch_items i
	JOIN projects p ON p.id = i.project_id
	LEFT JOIN proposals pr ON pr.project_id = i.project_id AND pr.number = i.proposal
	WHERE p.org_id = $1 AND ($2::uuid IS NULL OR i.batch_id = $2)
	ORDER BY i.created_at DESC, i.batch_id, p.slug
	LIMIT $3`

// Rows son los proyectos de un lote, o de los lotes más recientes de la organización (batch uuid.Nil).
func Rows(ctx context.Context, db BatchDB, org, batch uuid.UUID) ([]Row, error) {
	var one *uuid.UUID
	if batch != uuid.Nil {
		one = &batch
	}
	rows, err := db.Query(ctx, batchRows, org, one, maxRows)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var r Row
		var base int64
		if err := rows.Scan(&r.Batch, &r.Title, &r.Created, &r.Project, &r.Slug, &r.State, &r.Proposal, &base, &r.Files, &r.Detail, &r.ProposalState); err != nil {
			return nil, err
		}
		r.BaseTx = uint64(base)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Dicho dice en el idioma de ctx el Detail que un lote dejó guardado; otra cosa sale igual.
func Dicho(ctx context.Context, stored string) string {
	for _, t := range []idioma.Texto{textos.ProyectoBaseBLoteSinTiempo, textos.ProyectoBaseBLoteNoCabe, textos.ProyectoBaseBLoteMaxProyectos} {
		if stored == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	return stored
}
