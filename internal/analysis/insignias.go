package analysis

// Las insignias que no se sirven solas: la de cobertura, la de propuestas abiertas y, en un proyecto que no se ve sin cuenta,
// la del verde. Están apagadas de fábrica y solo una persona que mantenga el proyecto las publica: enseñan fuera algo que hoy
// solo ve quien tiene permiso. En un proyecto que no es público, además, hace falta permiso o la clave de insignias, que no
// sirve para nada más (internal/web/insignia_publicada.go). Ninguna función comprueba `project.settings`: lo hace quien llama.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Las insignias que se publican.
const (
	BadgeCoverage  = "cobertura"
	BadgeGreen     = "verde"
	BadgeProposals = "propuestas"
)

const badgeKeyPrefix = "jhi_"

// KnownBadges son las insignias que se publican a mano.
var KnownBadges = []string{BadgeCoverage, BadgeProposals, BadgeGreen}

// ErrBadge es pedir una insignia que no se publica a mano.
var ErrBadge = errors.New("la insignia es «cobertura», «propuestas» o «verde»")

// Publication es lo que un proyecto tiene publicado.
type Publication struct {
	Badges []string
	KeyAt  time.Time // cuándo se creó la clave de insignias; cero, no hay
}

// Has dice si badge está publicada.
func (p Publication) Has(badge string) bool { return slices.Contains(p.Badges, badge) }

func knownBadge(badge string) bool {
	return slices.Contains(KnownBadges, badge)
}

// Publication lee lo publicado y si hay clave.
func (s *Service) Publication(ctx context.Context, project uuid.UUID) (Publication, error) {
	list, err := s.Q.ListProjectBadges(ctx, project)
	if err != nil {
		return Publication{}, err
	}
	out := Publication{Badges: list}
	key, err := s.Q.GetProjectBadgeKey(ctx, project)
	switch {
	case err == nil:
		out.KeyAt = key.CreatedAt.Time
	case !errors.Is(err, pgx.ErrNoRows):
		return Publication{}, err
	}
	return out, nil
}

// BadgeShown dice si la insignia está publicada.
func (s *Service) BadgeShown(ctx context.Context, project uuid.UUID, badge string) (bool, error) {
	return s.Q.ProjectBadgePublished(ctx, store.ProjectBadgePublishedParams{ProjectID: project, Badge: badge})
}

// SetBadge publica o retira una insignia. Publicar, solo una persona; retirar es cerrar y lo hace cualquiera que mantenga.
// Repetirlo no es un error ni deja otro rastro.
func (s *Service) SetBadge(ctx context.Context, p store.Project, badge string, on bool, by authz.Actor, ip string) error {
	if !knownBadge(badge) {
		return ErrBadge
	}
	if on && !by.IsHuman() {
		return &AgentError{Msg: "Publicar una insignia enseña fuera datos del proyecto: la enciende una persona que lo mantenga, en Ajustes. No se cambió nada."}
	}
	action := audit.BadgeUnpublished
	if on {
		action = audit.BadgePublished
	}
	err := s.change(ctx, p, by, ip, action, map[string]any{"insignia": badge}, func(q *store.Queries, _ map[string]any) error {
		var n int64
		var err error
		if on {
			n, err = q.PublishProjectBadge(ctx, store.PublishProjectBadgeParams{ProjectID: p.ID, Badge: badge})
		} else {
			n, err = q.UnpublishProjectBadge(ctx, store.UnpublishProjectBadgeParams{ProjectID: p.ID, Badge: badge})
		}
		if err == nil && n == 0 {
			return errUnchanged
		}
		return err
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

// errUnchanged deshace la transacción de un cambio que no cambia nada: no queda en la auditoría.
var errUnchanged = errors.New("sin cambios")

// NewBadgeKey crea la clave de insignias del proyecto y la devuelve una sola vez; la anterior deja de valer. Solo una persona.
func (s *Service) NewBadgeKey(ctx context.Context, p store.Project, by authz.Actor, ip string) (string, error) {
	if !by.IsHuman() {
		return "", &AgentError{Msg: "La clave de insignias abre una imagen de un proyecto que no es público: la crea una persona que lo mantenga, en Ajustes. No se cambió nada."}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	key := badgeKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(key))
	err := s.change(ctx, p, by, ip, audit.BadgeKeyCreated, map[string]any{}, func(q *store.Queries, _ map[string]any) error {
		return q.SetProjectBadgeKey(ctx, store.SetProjectBadgeKeyParams{ProjectID: p.ID, KeyHash: hash[:]})
	})
	if err != nil {
		return "", err
	}
	return key, nil
}

// RemoveBadgeKey anula la clave. ErrNotFound si no había.
func (s *Service) RemoveBadgeKey(ctx context.Context, p store.Project, by authz.Actor, ip string) error {
	return s.change(ctx, p, by, ip, audit.BadgeKeyRemoved, map[string]any{}, func(q *store.Queries, _ map[string]any) error {
		n, err := q.DeleteProjectBadgeKey(ctx, p.ID)
		if err == nil && n == 0 {
			return ErrNotFound
		}
		return err
	})
}

// BadgeKeyOK dice si key es la clave de insignias del proyecto.
func (s *Service) BadgeKeyOK(ctx context.Context, project uuid.UUID, key string) (bool, error) {
	if !strings.HasPrefix(key, badgeKeyPrefix) || len(key) > 100 {
		return false, nil
	}
	row, err := s.Q.GetProjectBadgeKey(ctx, project)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	hash := sha256.Sum256([]byte(key))
	return subtle.ConstantTimeCompare(hash[:], row.KeyHash) == 1, nil
}

// CoverageTotals suma las líneas de los informes de cobertura vigentes del tronco; total 0 si no hay ninguno.
func (s *Service) CoverageTotals(ctx context.Context, project uuid.UUID) (covered, total int64, err error) {
	all, err := s.Reports(ctx, project)
	if err != nil {
		return 0, 0, err
	}
	covered, total = currentCoverage(all)
	return covered, total, nil
}

func currentCoverage(all []Report) (covered, total int64) {
	for _, r := range all {
		if r.Current && r.Kind == KindCoverage {
			covered += r.LinesCovered
			total += r.LinesTotal
		}
	}
	return covered, total
}
