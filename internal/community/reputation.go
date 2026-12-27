package community

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Niveles internos de reputación (decisión 8 de COMUNIDAD §11: internos, mueven cupos y prioridades; en público solo hechos).
const (
	LevelNew     = "nuevo"
	LevelKnown   = "conocido"
	LevelTrusted = "confianza"
)

// LevelLabel es el nombre que ve quien modera.
func LevelLabel(l string) string { return LevelLabelIn(enEspanol, l) }

// LevelLabelIn es LevelLabel en el idioma de ctx.
func LevelLabelIn(ctx context.Context, l string) string {
	switch l {
	case LevelTrusted:
		return textos.ComunidadDominioNivelConfianza.T(ctx)
	case LevelKnown:
		return textos.ComunidadDominioNivelConocido.T(ctx)
	}
	return textos.ComunidadDominioNivelNuevo.T(ctx)
}

// Reglas de la puntuación. Se sube con lands que siguen en el tronco y propuestas unidas; se baja con reversiones atribuidas,
// spam y reportes confirmados. Los lands cuentan hasta un tope para que el volumen no compre nivel.
const (
	keptCap          = 100
	pointsPerKept    = 1
	pointsPerRevert  = 8
	knownScore       = 10
	trustedScore     = 50
	sanctionScore    = -30 // con marcas por debajo de esto siempre es «nuevo»
	trustedMaxRevert = 10  // % máximo de lands revertidos para ser de confianza
	cleanDays        = 90  // sin reportes confirmados en este plazo para ser de confianza
	cacheTTL         = 10 * time.Minute
)

// Rep es la reputación de un responsable. Score y Level son internos; Kept, Reverted y Merged son hechos que sí se muestran.
type Rep struct {
	Level                           string
	Score                           int
	Kept, Reverted, Merged, MarksTo int
	ComputedAt                      time.Time
}

// Quotas son los cupos de una raíz según su nivel. Se aplican al responsable sumando a todos sus agentes.
type Quotas struct {
	OpenProposals     int // propuestas abiertas a la vez (las usa la sesión de Propuestas)
	ProposalsPerDay   int
	RevisionsPerDay   int // versiones de propuestas guardadas, contando la primera de cada una
	IssuesPerDay      int
	DiscussionsPerDay int
	ReportsPerDay     int
}

// QuotasFor da los cupos de un nivel (COMUNIDAD §6.3: 3 propuestas abiertas para nuevos, 10 para de confianza; 5 por día; 10 issues).
func QuotasFor(level string) Quotas {
	switch level {
	case LevelTrusted:
		return Quotas{OpenProposals: 10, ProposalsPerDay: 15, RevisionsPerDay: 150, IssuesPerDay: 40, DiscussionsPerDay: 20, ReportsPerDay: 20}
	case LevelKnown:
		return Quotas{OpenProposals: 5, ProposalsPerDay: 8, RevisionsPerDay: 60, IssuesPerDay: 20, DiscussionsPerDay: 8, ReportsPerDay: 10}
	}
	return Quotas{OpenProposals: 3, ProposalsPerDay: 5, RevisionsPerDay: 25, IssuesPerDay: 10, DiscussionsPerDay: 3, ReportsPerDay: 5}
}

// Reputation lee la reputación de un responsable; si no hay o está vieja la recalcula.
func (s *Service) Reputation(ctx context.Context, root uuid.UUID) (Rep, error) {
	r, err := s.q.GetReputation(ctx, root)
	if err == nil && time.Since(r.ComputedAt.Time) < cacheTTL {
		return repOf(r), nil
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Rep{}, err
	}
	return s.RecomputeReputation(ctx, root)
}

func repOf(r store.Reputation) Rep {
	return Rep{Level: r.Level, Score: int(r.Score), Kept: int(r.Kept), Reverted: int(r.Reverted), Merged: int(r.Merged), MarksTo: int(r.Marks), ComputedAt: r.ComputedAt.Time}
}

// RecomputeReputation recalcula desde el índice del tronco y las marcas, y guarda el resultado.
func (s *Service) RecomputeReputation(ctx context.Context, root uuid.UUID) (Rep, error) {
	fam, err := s.Family(ctx, root)
	if err != nil {
		return Rep{}, err
	}
	var kept, reverted int
	err = db.Joined{Pool: s.pool}.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE NOT rv), count(*) FILTER (WHERE rv) FROM (
		    SELECT EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = t.tx) AS rv
		    FROM trunk_index t
		    WHERE t.kind = 'land' AND `+authored+`$1))
		) x`, s.JigNames(ctx, fam)).Scan(&kept, &reverted)
	if err != nil {
		return Rep{}, err
	}
	sum, err := s.q.SumReputationMarks(ctx, root)
	if err != nil {
		return Rep{}, err
	}
	var recent int
	if err := (db.Joined{Pool: s.pool}).QueryRow(ctx, `
		SELECT count(*) FROM reputation_marks
		WHERE user_id = $1 AND kind IN ('spam', 'reporte-confirmado', 'propuesta-spam') AND created_at > now() - make_interval(days => $2)`,
		root, cleanDays).Scan(&recent); err != nil {
		return Rep{}, err
	}
	score := min(kept, keptCap)*pointsPerKept - reverted*pointsPerRevert + int(sum.Total)
	level := LevelNew
	switch {
	case int(sum.Total) <= sanctionScore:
	case score >= trustedScore && recent == 0 && (kept == 0 || reverted*100/max(kept+reverted, 1) <= trustedMaxRevert):
		level = LevelTrusted
	case score >= knownScore:
		level = LevelKnown
	}
	if err := s.q.UpsertReputation(ctx, store.UpsertReputationParams{
		UserID: root, Level: level, Score: int32(score), Kept: int32(kept), Reverted: int32(reverted), Merged: sum.Merged / 5, Marks: sum.Total,
	}); err != nil {
		return Rep{}, err
	}
	return Rep{Level: level, Score: score, Kept: kept, Reverted: reverted, Merged: int(sum.Merged / 5), MarksTo: int(sum.Total), ComputedAt: time.Now()}, nil
}

// QuotasOf son los cupos del responsable de una cuenta.
func (s *Service) QuotasOf(ctx context.Context, u store.User) (Quotas, Rep, error) {
	rep, err := s.Reputation(ctx, Root(u))
	if err != nil {
		return Quotas{}, rep, err
	}
	return QuotasFor(rep.Level), rep, nil
}

// RemoveProposalSpamMark quita la marca de una propuesta que se reabrió tras cerrarla como spam y recalcula.
func (s *Service) RemoveProposalSpamMark(ctx context.Context, root, project uuid.UUID, ref string) error {
	if _, err := (db.Joined{Pool: s.pool}).Exec(ctx,
		`DELETE FROM reputation_marks WHERE user_id = $1 AND kind = 'propuesta-spam' AND project_id = $2 AND ref = $3`,
		root, project, ref); err != nil {
		return err
	}
	_, err := s.RecomputeReputation(ctx, root)
	return err
}

// AddMark anota una marca de reputación a mano (por ejemplo «propuesta unida», que la sesión de Propuestas llama al unir).
func (s *Service) AddMark(ctx context.Context, root uuid.UUID, kind string, weight int, project *uuid.UUID, ref, note string, by *uuid.UUID) error {
	if err := s.q.AddReputationMark(ctx, store.AddReputationMarkParams{UserID: root, Kind: kind, Weight: int32(weight), ProjectID: project, Ref: ref, Note: clip(note, 300), CreatedBy: by}); err != nil {
		return err
	}
	_, err := s.RecomputeReputation(ctx, root)
	return err
}
