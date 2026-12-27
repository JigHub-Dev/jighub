package analysis

// Los informes como check de un @N: el proyecto dice con qué gravedad y con qué cobertura falla, y jighub escribe su estado en
// los checks de siempre (internal/checks), con nombres que solo él usa. El de resultados solo existe para quien ve los
// resultados (checks.Sight); el de cobertura se ve como cualquier otro. Ninguno cuenta lo que hay en el informe.
//
// Por omisión el umbral de gravedad solo cuenta lo nuevo: un resultado abierto es nuevo si el informe de la misma herramienta y
// categoría del último @N verde anterior no lo traía (misma huella). Sin verde anterior, o sin ese informe en él, todo lo
// abierto es nuevo: sin con qué comparar no se da nada por viejo.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/checks"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Los checks que escribe jighub a partir de los informes.
const (
	CheckResults  = checks.OwnPrefix + "analisis" // solo lo ve quien ve los resultados (checks.Sight)
	CheckCoverage = checks.PublicCoverage
)

// Settings es lo que el proyecto pide a sus informes.
type Settings struct {
	GateSeverity string // critical | high | medium | low: falla con un resultado así o más grave; vacío, sin check
	GateCoverage int    // porcentaje mínimo de líneas cubiertas; 0, sin check
	Notify       bool   // avisar a quien mantiene de un resultado de seguridad grave nuevo
	GateAll      bool   // el umbral cuenta todo lo abierto, no solo lo nuevo frente al último @N verde
}

// ErrSettings es pedir un umbral que no existe.
var ErrSettings = idioma.NuevoError(textos.CodigoAnalisisAjustesMalos)

// gateRank es el puesto (0, lo más grave) hasta el que falla cada umbral. Un resultado sin gravedad de seguridad ocupa el de
// su nivel: error como alta, warning como media y note como baja (sarif.go).
var gateRank = map[string]int16{"critical": 0, "high": 1, "medium": 2, "low": 3}

// AgentError es la negativa a un agente que relajaría lo que el proyecto pide a sus informes.
type AgentError struct {
	Msg string
	say func(context.Context) string // la misma negativa en el idioma de quien mira; nil, solo Msg
}

func (e *AgentError) Error() string { return e.Msg }

// In es la negativa en el idioma de ctx.
func (e *AgentError) In(ctx context.Context) string {
	if e.say == nil {
		return e.Msg
	}
	return e.say(ctx)
}

// spanish es el contexto de lo que se escribe siempre en español: la API, los registros y lo que se guarda.
func spanish() context.Context { return idioma.Con(context.Background(), string(idioma.ES)) }

func agentError(say func(context.Context) string) *AgentError {
	return &AgentError{Msg: say(spanish()), say: say}
}

// relaxed dice qué relaja next frente a old; vacío si no relaja nada.
func relaxed(ctx context.Context, old, next Settings) string {
	var out []string
	if old.GateSeverity != "" && (next.GateSeverity == "" || gateRank[next.GateSeverity] < gateRank[old.GateSeverity]) {
		out = append(out, textos.CodigoAnalisisRelajaGravedad.T(ctx, old.GateSeverity))
	}
	if next.GateCoverage < old.GateCoverage {
		out = append(out, textos.CodigoAnalisisRelajaCob.T(ctx, strconv.Itoa(old.GateCoverage)))
	}
	if old.GateAll && !next.GateAll {
		out = append(out, textos.CodigoAnalisisRelajaTodo.T(ctx))
	}
	if old.Notify && !next.Notify {
		out = append(out, textos.CodigoAnalisisRelajaAviso.T(ctx))
	}
	return strings.Join(out, ", ")
}

// Settings lee los ajustes; sin ellos, sin umbrales y con aviso.
func (s *Service) Settings(ctx context.Context, project uuid.UUID) (Settings, error) {
	return settingsOf(ctx, s.Q, project)
}

func settingsOf(ctx context.Context, q store.Querier, project uuid.UUID) (Settings, error) {
	r, err := q.GetAnalysisSettings(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return Settings{Notify: true}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	return Settings{GateSeverity: r.GateSeverity, GateCoverage: int(r.GateCoverage), Notify: r.Notify, GateAll: r.GateAll}, nil
}

// SaveSettings guarda los ajustes y pone al día los checks de los @N con informes vigentes. Quien llama comprueba que by
// mantiene el proyecto. Un agente solo puede endurecerlos; la regla vale para todas las rutas.
func (s *Service) SaveSettings(ctx context.Context, p store.Project, in Settings, by authz.Actor, ip string) error {
	if _, known := gateRank[in.GateSeverity]; !known && in.GateSeverity != "" || in.GateCoverage < 0 || in.GateCoverage > 100 {
		return ErrSettings
	}
	detail := map[string]any{"gravedad": in.GateSeverity, "cobertura": in.GateCoverage, "aviso": in.Notify, "todo_lo_abierto": in.GateAll}
	err := s.change(ctx, p, by, ip, audit.AnalysisSettings, detail, func(q *store.Queries, _ map[string]any) error {
		if by.Kind == "agent" {
			// Con el cerrojo del proyecto puesto (change): lo que se compara es lo que se va a sustituir.
			old, err := settingsOf(ctx, q, p.ID)
			if err != nil {
				return err
			}
			if relaxed(ctx, old, in) != "" {
				return agentError(func(c context.Context) string { return textos.CodigoAnalisisRelaja.T(c, relaxed(c, old, in)) })
			}
		}
		return q.UpsertAnalysisSettings(ctx, store.UpsertAnalysisSettingsParams{ProjectID: p.ID, GateSeverity: in.GateSeverity,
			GateCoverage: int16(in.GateCoverage), Notify: in.Notify, GateAll: in.GateAll})
	})
	return s.triaged(ctx, p, by, err)
}

// triaged pone al día los checks tras un cambio de una persona que salió bien (also: otros @N además de los vigentes).
func (s *Service) triaged(ctx context.Context, p store.Project, by authz.Actor, err error, also ...uint64) error {
	if err != nil || s.Checks == nil {
		return err
	}
	all, rerr := s.Reports(context.WithoutCancel(ctx), p.ID)
	if rerr != nil {
		slog.WarnContext(ctx, "análisis: no se pudieron poner al día los checks", "proyecto", p.Slug, "error", rerr)
		return nil
	}
	txs := also
	for _, r := range all {
		if r.Current {
			txs = append(txs, r.Tx)
		}
	}
	slices.Sort(txs)
	s.Recheck(ctx, p, by.ID, slices.Compact(txs)...)
	return nil
}

// verdict es el estado que debe tener un check.
type verdict struct{ name, state, summary string }

// Los resúmenes no dicen cuántos resultados hay ni cuáles: el check lo ve quien lee el proyecto y los resultados, no.
const (
	resultsPass    = "Pasa el umbral de análisis del proyecto."                                                      // idioma: no
	resultsFail    = "No pasa el umbral de análisis del proyecto. Los resultados los ve quien puede entrar cambios." // idioma: no
	resultsPartial = "El informe no cupo entero: no se puede dar por bueno."                                         // idioma: no
	coveragePass   = "La cobertura llega al mínimo del proyecto."                                                    // idioma: no
	coverageFail   = "La cobertura no llega al mínimo del proyecto."                                                 // idioma: no
	coverageEmpty  = "El informe de cobertura no trae líneas de archivos del proyecto."                              // idioma: no
	gateOff        = "El proyecto ya no pide este umbral."                                                           // idioma: no
	gateNoReports  = "No queda ningún informe en este cambio."                                                       // idioma: no
)

// judgeResults: failing son los resultados abiertos (y nuevos, si solo se cuenta lo nuevo) del umbral o peores; partial, que algún informe dejó resultados fuera.
func judgeResults(failing int64, partial bool) verdict {
	switch {
	case failing > 0:
		return verdict{CheckResults, checks.Failure, resultsFail}
	case partial:
		return verdict{CheckResults, checks.Error, resultsPartial}
	}
	return verdict{CheckResults, checks.Success, resultsPass}
}

func judgeCoverage(minimum int, covered, total int64) verdict {
	switch {
	case total <= 0:
		return verdict{CheckCoverage, checks.Error, coverageEmpty}
	case covered*100 < int64(minimum)*total:
		return verdict{CheckCoverage, checks.Failure, coverageFail}
	}
	return verdict{CheckCoverage, checks.Success, coveragePass}
}

// verdicts son los checks que tx debe tener según sus informes y los ajustes.
func (s *Service) verdicts(ctx context.Context, project uuid.UUID, tx uint64) ([]verdict, error) {
	set, err := s.Settings(ctx, project)
	if err != nil {
		return nil, err
	}
	all, err := s.Reports(ctx, project)
	if err != nil {
		return nil, err
	}
	var sarif, coverage int
	var partial bool
	var covered, total int64
	for _, r := range all {
		switch {
		case r.Tx != tx:
		case r.Kind == KindSARIF:
			sarif++
			partial = partial || r.Omitted > 0
		case r.Kind == KindCoverage:
			coverage++
			covered += r.LinesCovered
			total += r.LinesTotal
		}
	}
	var out []verdict
	// Sin umbral o sin informes no se crea un check; el que ya estaba deja de decir lo de antes.
	stale := func(name string, off bool) error {
		if _, err := s.Checks.Analysis(ctx, project, tx, name); errors.Is(err, checks.ErrNoCheck) {
			return nil
		} else if err != nil {
			return err
		}
		if off {
			out = append(out, verdict{name, checks.Success, gateOff})
		} else {
			out = append(out, verdict{name, checks.Pending, gateNoReports})
		}
		return nil
	}
	thresholds, err := s.Thresholds(ctx, project)
	if err != nil {
		return nil, err
	}
	var base int64 // el @N con el que se compara; 0, con ninguno: todo es nuevo
	if !set.GateAll {
		if base, err = s.Q.LastGreenBefore(ctx, store.LastGreenBeforeParams{ProjectID: project, Tx: int64(tx)}); err != nil {
			return nil, err
		}
	}
	failing := func(maxRank int16, tool string) (int64, error) {
		return s.Q.CountAnalysisAtRank(ctx, store.CountAnalysisAtRankParams{ProjectID: project, Tx: int64(tx), MaxRank: maxRank,
			Tool: tool, AllOpen: set.GateAll, BaseTx: base})
	}
	var asked, cut bool // algún umbral mira resultados de este @N; alguno de los que mira no cupo entero
	var bad int64
	var cov verdict
	var trunkFindings, trunkCoverage bool // hay umbrales de esa clase marcados para el principal
	if set.GateSeverity != "" && sarif > 0 {
		n, err := failing(gateRank[set.GateSeverity], "")
		if err != nil {
			return nil, err
		}
		asked, bad, cut = true, n, partial
	}
	if set.GateCoverage > 0 && coverage > 0 {
		cov = judgeCoverage(set.GateCoverage, covered, total)
	}
	for _, t := range thresholds {
		if !t.Trunk {
			continue
		}
		n, short, hit, lines := trunkReports(t, all, tx)
		if t.Kind == ThresholdCoverage {
			trunkCoverage = true
			if n > 0 {
				cov = worse(cov, judgeCoverage(t.Min, hit, lines))
			}
			continue
		}
		trunkFindings = true
		if n > 0 {
			count, err := failing(findingRank[t.Level], t.Tool)
			if err != nil {
				return nil, err
			}
			asked, bad, cut = true, bad+count, cut || short
		}
	}
	if asked {
		out = append(out, judgeResults(bad, cut))
	} else if err := stale(CheckResults, set.GateSeverity == "" && !trunkFindings); err != nil {
		return nil, err
	}
	if cov.name != "" {
		out = append(out, cov)
	} else if err := stale(CheckCoverage, set.GateCoverage == 0 && !trunkCoverage); err != nil {
		return nil, err
	}
	return out, nil
}

// txsFrom son tx y los @N más altos con un informe vigente: se compararon, o se comparan ahora, con lo que llega de tx cuando
// los informes entran desordenados.
func (s *Service) txsFrom(ctx context.Context, project uuid.UUID, tx uint64) []uint64 {
	txs := []uint64{tx}
	all, err := s.Reports(context.WithoutCancel(ctx), project)
	if err != nil {
		return txs
	}
	for _, r := range all {
		if r.Current && r.Kind == KindSARIF && r.Tx > tx {
			txs = append(txs, r.Tx)
		}
	}
	slices.Sort(txs)
	return slices.Compact(txs)
}

// Recheck escribe los checks de análisis de esos @N en nombre de by. Un fallo se anota y no rompe lo que se estaba haciendo.
func (s *Service) Recheck(ctx context.Context, p store.Project, by uuid.UUID, txs ...uint64) {
	if s.Checks == nil || len(txs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	u, err := s.Q.GetUser(ctx, by)
	if err != nil {
		slog.WarnContext(ctx, "análisis: no se pudieron poner al día los checks", "proyecto", p.Slug, "error", err)
		return
	}
	actor := checks.Actor{Kind: "user", ID: &u.ID, Name: u.Handle}
	if u.Kind == "agent" {
		actor.Kind = "agent"
	}
	for _, tx := range txs {
		var written []verdict
		// Otro envío a la vez puede cambiar las cuentas entre leerlas y escribir: se miran otra vez después de escribir.
		for range 3 {
			now, err := s.verdicts(ctx, p.ID, tx)
			if err != nil {
				slog.WarnContext(ctx, "análisis: no se pudieron leer los checks", "proyecto", p.Slug, "tx", tx, "error", err)
				break
			}
			if slices.Equal(now, written) {
				break
			}
			for _, v := range now {
				if _, _, err := s.Checks.ReportAnalysis(ctx, p, tx, actor, checks.Input{Name: v.name, State: v.state, Summary: v.summary}); err != nil {
					slog.WarnContext(ctx, "análisis: no se pudo escribir el check", "proyecto", p.Slug, "tx", tx, "check", v.name, "error", err)
				}
			}
			written = now
		}
	}
}
