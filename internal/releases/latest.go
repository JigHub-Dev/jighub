package releases

// «La última» versión (la de la dirección fija de descarga, la portada y `releases/latest`) se decide como en GitHub: por número de
// versión y no por cuál se publicó después, así que un arreglo de una línea vieja no pasa por delante. Quien mantiene puede
// marcar otra a mano; la marca se quita sola al publicar una con un número mayor que todas.

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
)

// versionRE separa «v1.2.3-rc1» en lo de delante, los números y lo de detrás.
var versionRE = regexp.MustCompile(`^([a-z._-]*)([0-9]+(?:\.[0-9]+)*)(.*)$`)

type version struct {
	prefix, suffix string
	nums           []uint64
}

func parseVersion(tag string) (version, bool) {
	m := versionRE.FindStringSubmatch(strings.ToLower(tag))
	if m == nil {
		return version{}, false
	}
	// «v1», «1» y «release-v1»/«release-1» son la misma familia.
	v := version{prefix: strings.TrimRight(strings.TrimSuffix(m[1], "v"), "._-"), suffix: m[3]}
	for _, part := range strings.Split(m[2], ".") {
		n, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return version{}, false
		}
		v.nums = append(v.nums, n)
	}
	return v, true
}

// newerVersion dice si la etiqueta a lleva un número de versión mayor que b. Sin número que comparar (o de familias distintas) es
// falso en los dos sentidos, y entonces manda la fecha.
func newerVersion(a, b string) bool {
	x, okx := parseVersion(a)
	y, oky := parseVersion(b)
	if !okx || !oky || x.prefix != y.prefix {
		return false
	}
	for i := 0; i < max(len(x.nums), len(y.nums)); i++ {
		var n, m uint64
		if i < len(x.nums) {
			n = x.nums[i]
		}
		if i < len(y.nums) {
			m = y.nums[i]
		}
		if n != m {
			return n > m
		}
	}
	return x.suffix == "" && y.suffix != "" // «2.0.0» va después de «2.0.0-rc1»
}

// pickLatest elige entre las publicadas que no son preliminares, dadas de la más reciente a la más antigua.
func pickLatest(rows []store.ListLatestCandidatesRow) string {
	if len(rows) == 0 {
		return ""
	}
	best := rows[0]
	for _, r := range rows[1:] {
		switch {
		case r.LatestMarkedAt.Valid && (!best.LatestMarkedAt.Valid || r.LatestMarkedAt.Time.After(best.LatestMarkedAt.Time)):
			best = r
		case !best.LatestMarkedAt.Valid && newerVersion(r.Tag, best.Tag):
			best = r
		}
	}
	return best.Tag
}

// Latest es la última versión publicada que no es preliminar (nil si no hay).
func (s *Service) Latest(ctx context.Context, projectID uuid.UUID) (*Release, error) {
	rows, err := s.q.ListLatestCandidates(ctx, projectID)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	rel, err := s.Get(ctx, projectID, pickLatest(rows))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rel, nil
}

// latestRefusal dice por qué rel no admite que se le ponga (on) o se le quite la marca de «la última».
func latestRefusal(rel Release, on bool) error {
	if rel.Draft || (on && rel.Prerelease) {
		return textos.EntregaAConTexto(fail("%s", textos.EntregaDLatestOnly.En(idioma.ES)), textos.EntregaDLatestOnly)
	}
	if on && !rel.Withdrawn.IsZero() {
		return failEntregaA(func(ctx context.Context) string { return textos.EntregaDLatestWithdrawn.T(ctx, rel.Tag) })
	}
	return nil
}

// CheckLatest mira, antes de editar una versión, si SetLatest la va a admitir después; pre es como quedará si la edición la cambia.
func (s *Service) CheckLatest(ctx context.Context, p store.Project, tag string, on bool, pre *bool) error {
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil {
		return err
	}
	if pre != nil {
		rel.Prerelease = *pre
	}
	return latestRefusal(rel, on)
}

// SetLatest marca una versión publicada como «la última», o le quita la marca. Quien llama ya comprobó que puede hacer land; con
// un nombre protegido hace falta además poder mantenerlo.
func (s *Service) SetLatest(ctx context.Context, p store.Project, who trunks.Actor, tag string, on bool) (Release, error) {
	defer s.lockTag(p.ID, tag)()
	rel, err := s.Get(ctx, p.ID, tag)
	if err != nil {
		return Release{}, err
	}
	if err := latestRefusal(rel, on); err != nil {
		return Release{}, err
	}
	if err := s.guardPublished(ctx, p, who, rel); err != nil {
		return Release{}, err
	}
	var moved *Release
	defer func() { // después de soltar s.latest: avisar puede tardar
		if moved != nil {
			s.edited(ctx, p, *moved, who, "latest")
		}
	}()
	s.latest.Lock()
	defer s.latest.Unlock()
	if !on && !rel.MarkedLatest {
		return rel, nil
	}
	if err := s.q.ClearLatestMarks(ctx, p.ID); err != nil {
		return Release{}, err
	}
	if on {
		if err := s.q.MarkReleaseLatest(ctx, rel.ID); err != nil {
			return Release{}, err
		}
	}
	out, err := s.Get(ctx, p.ID, tag)
	if err == nil && on != rel.MarkedLatest { // volver a marcar la que ya lo estaba no es un cambio
		moved = &out
	}
	return out, err
}

// settleLatest ajusta la marca al publicar: se pone en la nueva si lo pidieron, y se quita de la que la tenía si la nueva lleva un
// número mayor que todas.
func (s *Service) settleLatest(ctx context.Context, p store.Project, rel Release, mark bool) error {
	if rel.Prerelease {
		return nil
	}
	s.latest.Lock()
	defer s.latest.Unlock()
	if !mark {
		rows, err := s.q.ListLatestCandidates(ctx, p.ID)
		if err != nil {
			return err
		}
		marked := false
		for _, r := range rows {
			marked = marked || r.LatestMarkedAt.Valid
			if r.Tag != rel.Tag && !newerVersion(rel.Tag, r.Tag) {
				return nil
			}
		}
		if !marked {
			return nil
		}
	}
	if err := s.q.ClearLatestMarks(ctx, p.ID); err != nil {
		return err
	}
	if mark {
		return s.q.MarkReleaseLatest(ctx, rel.ID)
	}
	return nil
}
