package issues

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Estimaciones: cada proyecto elige si estima sus issues y con qué escala. Se guardan siempre como puntos; las tallas son
// nombres de unos puntos fijos, así las sumas de hitos y tableros valen en las dos escalas. Con la escala apagada no se enseñan
// ni se pueden poner, y lo ya puesto se conserva. Quién puede ponerlas y cambiar la escala lo comprueba quien llama.

const (
	EstimatePoints = "points"
	EstimateSizes  = "sizes"
	MaxEstimate    = 999
	// NoEstimate es cómo se busca «sin estimar»: `estimacion:ninguna`.
	NoEstimate = "ninguna"
)

// EstimateSizeValues son las tallas y los puntos que vale cada una, de menor a mayor.
var EstimateSizeValues = []struct {
	Name   string
	Points int
}{{"XS", 1}, {"S", 2}, {"M", 3}, {"L", 5}, {"XL", 8}, {"XXL", 13}}

// Errores que la web muestra tal cual.
var (
	ErrEstimate      = errors.New("una estimación es un número entero de 0 a 999; en un proyecto que estima en tallas, XS, S, M, L, XL o XXL")
	ErrEstimatesOff  = errors.New("este proyecto no usa estimaciones: se encienden en Ajustes → Secciones")
	ErrEstimateScale = errors.New("la escala de estimación es points, sizes o vacía (apagada)")
)

// EstimateValue lee «5», «3.0» o «M» sin mirar la escala del proyecto.
func EstimateValue(s string) (int, bool) {
	s = strings.TrimSpace(s)
	for _, t := range EstimateSizeValues {
		if strings.EqualFold(s, t.Name) {
			return t.Points, true
		}
	}
	// Jira y las hojas de cálculo escriben «3.0».
	if whole, frac, ok := strings.Cut(s, "."); ok && strings.Trim(frac, "0") == "" {
		s = whole
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > MaxEstimate || strings.HasPrefix(s, "+") {
		return 0, false
	}
	return n, true
}

// ParseEstimate lee lo que escribe alguien en un proyecto con esa escala; vacío quita la estimación (nil).
func ParseEstimate(scale, s string) (*int32, error) {
	s = strings.TrimSpace(s)
	if scale == "" {
		return nil, ErrEstimatesOff
	}
	if s == "" {
		return nil, nil
	}
	n, ok := EstimateValue(s)
	if !ok {
		return nil, ErrEstimate
	}
	isSize := slices.ContainsFunc(EstimateSizeValues, func(t struct {
		Name   string
		Points int
	}) bool {
		return t.Points == n
	})
	_, numErr := strconv.ParseFloat(s, 64)
	if (scale == EstimateSizes && !isSize) || (scale == EstimatePoints && numErr != nil) {
		return nil, ErrEstimate
	}
	v := int32(n)
	return &v, nil
}

// EstimateLabel es cómo se escribe una estimación en una escala: «M» o «3». Unos puntos que no son de ninguna talla (el
// proyecto cambió de escala) se quedan en número.
func EstimateLabel(scale string, points int) string {
	if scale == EstimateSizes {
		for _, t := range EstimateSizeValues {
			if t.Points == points {
				return t.Name
			}
		}
	}
	return strconv.Itoa(points)
}

// EstimateText es la estimación para leer: «3 pt» o «M».
func EstimateText(label string) string {
	if _, err := strconv.Atoi(label); err == nil {
		return label + " pt"
	}
	return label
}

// estimateExpr lee el valor de `estimacion:`: «3», «M», «>3», «<=L» o «2..8». Devuelve el mínimo y el máximo (nil = sin tope).
func estimateExpr(v string) (lo, hi *int, ok bool) {
	read := func(s string) (*int, bool) {
		n, ok := EstimateValue(s)
		return &n, ok
	}
	if a, b, found := strings.Cut(v, ".."); found {
		lo, ok1 := read(a)
		hi, ok2 := read(b)
		return lo, hi, ok1 && ok2
	}
	for _, op := range []string{">=", "<=", ">", "<"} {
		rest, found := strings.CutPrefix(v, op)
		if !found {
			continue
		}
		n, ok := read(rest)
		if !ok {
			return nil, nil, false
		}
		switch op {
		case ">=":
			return n, nil, true
		case "<=":
			return nil, n, true
		case ">":
			*n++
			return n, nil, true
		}
		*n--
		return nil, n, true
	}
	n, ok := read(v)
	return n, n, ok
}

// EstimateBounds junta todos los `estimacion:` de la búsqueda: se cumplen a la vez.
func (q Query) EstimateBounds() (lo, hi *int) {
	for _, e := range q.Estimate {
		a, b, ok := estimateExpr(e)
		if !ok {
			continue
		}
		if a != nil && (lo == nil || *a > *lo) {
			lo = a
		}
		if b != nil && (hi == nil || *b < *hi) {
			hi = b
		}
	}
	return lo, hi
}

// MatchEstimate dice si una estimación (nil: sin ella) pasa los filtros de la búsqueda. Lo usa quien filtra en memoria.
func (q Query) MatchEstimate(v *int) bool {
	if q.Estimated == "*" && v == nil || q.Estimated == NoEstimate && v != nil {
		return false
	}
	lo, hi := q.EstimateBounds()
	if lo != nil && (v == nil || *v < *lo) {
		return false
	}
	return hi == nil || (v != nil && *v <= *hi)
}

// EstimateScale es la escala del proyecto; vacía si no estima.
func (s *Service) EstimateScale(ctx context.Context, projectID uuid.UUID) (string, error) {
	scale, err := s.q.GetEstimateScale(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return scale, err
}

// SetEstimateScale enciende, cambia o apaga (vacía) las estimaciones del proyecto. No borra ninguna.
func (s *Service) SetEstimateScale(ctx context.Context, p conv.Project, scale string) error {
	switch scale {
	case "":
		return s.q.DeleteEstimateScale(ctx, p.ID)
	case EstimatePoints, EstimateSizes:
		return s.q.UpsertEstimateScale(ctx, store.UpsertEstimateScaleParams{ProjectID: p.ID, Scale: scale})
	}
	return ErrEstimateScale
}

// SetEstimate pone o quita (vacío) la estimación de un issue y deja su evento en la línea de tiempo.
func (s *Service) SetEstimate(ctx context.Context, p conv.Project, number int, actor conv.Actor, text string) error {
	scale, err := s.EstimateScale(ctx, p.ID)
	if err != nil {
		return err
	}
	v, err := ParseEstimate(scale, text)
	if err != nil {
		return err
	}
	old, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	from, to := "", ""
	if old.Estimate != nil {
		from = EstimateLabel(scale, *old.Estimate)
	}
	if v != nil {
		to = EstimateLabel(scale, int(*v))
	}
	if from == to {
		return nil
	}
	if _, err := s.q.SetIssueEstimate(ctx, store.SetIssueEstimateParams{ProjectID: p.ID, Number: int32(number), Estimate: v}); err != nil {
		return err
	}
	return s.conv.RecordEvent(ctx, Subject(p, number), actor, "estimated", map[string]any{"from": from, "to": to})
}

// fillEstimates escribe la estimación de cada issue en la escala de su proyecto, y la quita de los que no estiman.
func (s *Service) fillEstimates(ctx context.Context, items []*Issue) error {
	var ids []uuid.UUID
	for _, i := range items {
		if i.Estimate != nil && !slices.Contains(ids, i.ProjectID) {
			ids = append(ids, i.ProjectID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.q.ListEstimateScales(ctx, ids)
	if err != nil {
		return err
	}
	scales := map[uuid.UUID]string{}
	for _, r := range rows {
		scales[r.ProjectID] = r.Scale
	}
	for _, i := range items {
		if i.Estimate == nil {
			continue
		}
		if scale := scales[i.ProjectID]; scale != "" {
			i.EstimateLabel = EstimateLabel(scale, *i.Estimate)
		} else {
			i.Estimate = nil
		}
	}
	return nil
}
