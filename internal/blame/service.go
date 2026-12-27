package blame

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxLines es el tope de líneas con autoría: más allá, la vista de archivo se muestra sin ella y lo dice.
const MaxLines = 20000

// maxBytes es el archivo más grande que la vista pinta entero, y por tanto el más grande con autoría.
const maxBytes = 1 << 20

// runsVersion marca cómo se calculó lo guardado (desde 1, con las líneas de la vista). Va en el primer tramo, que una versión
// anterior lee igual: lo que no la traiga se vuelve a calcular.
const runsVersion = 1

type storedRun struct {
	Run
	V int `json:"v,omitempty"`
}

// ErrNotComputable dice que el archivo no admite autoría por línea (binario, muy grande, borrado).
var ErrNotComputable = idioma.NuevoError(textos.RevisionTroncoSinAutoriaPorLinea)

// Service calcula y guarda la autoría por línea. El resultado depende solo de (proyecto, ruta, @N de la versión), que es
// inmutable, así que la caché en PostgreSQL no vence nunca.
type Service struct {
	Q  store.Querier
	JD Source
}

// Source es lo que Service le pide a jig; lo cumple *jigd.Client.
type Source interface {
	Blame(ctx context.Context, project, path string, tx uint64) (jigd.BlameResult, error)
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
}

// Result es la autoría de una versión de un archivo.
type Result struct {
	Tx          uint64   // @N de la versión descrita (el último que tocó el archivo)
	LineTx      []uint64 // por línea (desde la 0), el @N que la introdujo
	RenamedFrom []string // rutas por las que pasó el archivo antes del nombre actual (de la más reciente a la más vieja)
	Truncated   bool     // jig recortó la historia: las líneas más viejas se atribuyen al cambio más antiguo que recorrió
}

// VersionFor dice qué @N escribió la versión del archivo que existe en `tx`, o ErrNotComputable si en `tx` no existe.
func (s *Service) VersionFor(ctx context.Context, project store.Project, path string, tx uint64) (uint64, error) {
	lt, err := s.Q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: project.ID, Path: path, Tx: int64(tx)})
	if err != nil {
		return 0, err
	}
	if lt.Op == "delete" {
		return 0, ErrNotComputable
	}
	return uint64(lt.Tx), nil
}

// Cached devuelve la autoría ya guardada de la versión vtx, si existe.
func (s *Service) Cached(ctx context.Context, project store.Project, path string, vtx uint64) (Result, bool, error) {
	row, err := s.Q.GetBlame(ctx, store.GetBlameParams{ProjectID: project.ID, Path: path, Tx: int64(vtx)})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Result{}, false, nil
		}
		return Result{}, false, err
	}
	var stored []storedRun
	if err := json.Unmarshal(row.Runs, &stored); err != nil || len(stored) > 0 && stored[0].V < runsVersion {
		return Result{}, false, nil // caché corrupta o de antes de Realign: se recalcula
	}
	runs := make([]Run, len(stored))
	for i, r := range stored {
		runs[i] = r.Run
	}
	return Result{Tx: vtx, LineTx: Expand(runs, int(row.NLines)), Truncated: row.Truncated, RenamedFrom: row.RenamedFrom}, true, nil
}

// fromJig pide la atribución del archivo entero a jigd (`blame`, P4.2).
func (s *Service) fromJig(ctx context.Context, project store.Project, path string, vtx uint64) (Result, error) {
	br, err := s.JD.Blame(ctx, project.JigdProject, path, vtx)
	if err != nil {
		if jigd.IsUnsupportedFile(err) || jigd.IsNotFound(err) {
			return Result{}, ErrNotComputable
		}
		return Result{}, err
	}
	lineTx := make([]uint64, br.Lines)
	for _, r := range br.Ranges {
		tx := vtx // origen desconocido: se atribuye a la versión que se mira
		if r.Tx != nil {
			tx = *r.Tx
		}
		for l := max(r.From, 1); l <= r.To && l <= br.Lines; l++ {
			lineTx[l-1] = tx
		}
	}
	for i, tx := range lineTx {
		if tx == 0 {
			lineTx[i] = vtx
		}
	}
	return Result{Tx: vtx, LineTx: lineTx, Truncated: br.Truncated, RenamedFrom: br.RenamedFrom}, nil
}

// save guarda la autoría de una versión (inmutable: la caché no vence).
func (s *Service) save(ctx context.Context, project store.Project, path string, res Result) error {
	if authz.DiskFull() { // es una caché: la página la enseña igual y se guarda cuando haya sitio
		return nil
	}
	var stored []storedRun
	for _, r := range Runs(res.LineTx) {
		stored = append(stored, storedRun{Run: r})
	}
	if len(stored) > 0 {
		stored[0].V = runsVersion
	}
	runs, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	// Un archivo que nunca se renombró llega con la lista en nil, que pgx guarda como NULL y la columna (NOT NULL) rechaza:
	// sin esto la autoría de esos archivos jamás se guardaba y la página esperaba en vano los 700 ms de blameWait.
	renamed := res.RenamedFrom
	if renamed == nil {
		renamed = []string{}
	}
	return s.Q.PutBlame(ctx, store.PutBlameParams{
		ProjectID: project.ID, Path: path, Tx: int64(res.Tx), NLines: int32(len(res.LineTx)), Runs: runs,
		Truncated: res.Truncated, RenamedFrom: renamed,
	})
}

// Compute pide la autoría de la versión vtx a jigd, la ajusta a las líneas de la vista y la guarda.
func (s *Service) Compute(ctx context.Context, project store.Project, path string, vtx uint64) (Result, error) {
	res, err := s.fromJig(ctx, project, path, vtx)
	if err != nil {
		return Result{}, err
	}
	data, _, err := s.JD.ReadFile(ctx, project.JigdProject, vtx, path, maxBytes)
	if err != nil {
		return Result{}, err
	}
	res.LineTx = Realign(res.LineTx, data)
	return res, s.save(ctx, project, path, res)
}
