package proposals

// Lo que niega «Unir» fuera de la propuesta en sí: el bloqueo de quien une, el sitio en la cuenta, la copia en jig y el aviso de
// las zonas protegidas. Como en falta.go, cada punto pregunta a lo mismo que decide al unir; aquí no hay reglas propias.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"jighub/internal/community"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// needBlocked son los bloqueos del proyecto y de la organización, los que miran la API y la web antes de unir.
func (s *Service) needBlocked(ctx context.Context, p store.Project, who Asker, add func(MergeNeed)) {
	if !who.CanLand || s.community == nil {
		return
	}
	blocked := func(detail, person saying) {
		add(needOf("blocked", NeedBlocked, says(textos.RevisionUnionCuentaBloqueada), detail, person, says(textos.RevisionUnionQuitenBloqueo)))
	}
	unread := func(err error) {
		slog.WarnContext(ctx, "propuestas: no se pudo comprobar el bloqueo", "proyecto", p.Slug, "error", err)
		add(needOf("blocked", NeedMissing, says(textos.ErroresRSinComprobarBloqueo), nil, nil, says(textos.RevisionUnionVuelveAMirar)))
	}
	switch in, err := s.community.BlockedInProject(ctx, p.ID, who.User); {
	case err != nil:
		unread(err)
		return
	case in:
		blocked(says(textos.RevisionUnionBloqueadaAqui), says(textos.RevisionUnionQuienMantiene))
		return
	}
	switch err := s.community.CheckOrgBlock(ctx, p, who.User); {
	case community.IsUser(err):
		blocked(errSaid(err), says(textos.RevisionUnionQuienOrganizacion))
	case err != nil:
		unread(err)
	}
}

// needSpace es el tope de espacio: mergeFits con el mismo plan que la unión. Sin tope no se calcula nada.
func (s *Service) needSpace(ctx context.Context, p store.Project, pr Proposal, who Asker, add func(MergeNeed)) {
	if !who.CanLand || s.Space == nil || !s.Space.Enforced() {
		return
	}
	err := func() error {
		owner, err := s.Space.OwnerOf(ctx, p.OrgID)
		if err != nil {
			return err
		}
		bounded, cancel := context.WithTimeout(ctx, mergeFitsWait)
		defer cancel()
		if st, err := s.Space.Measure(bounded, owner); err == nil && st.Unlimited() {
			return nil
		}
		held, release, err := s.ReserveView(ctx, pr)
		if err != nil {
			return err
		}
		defer release()
		m, _, err := s.plan(held, p, pr)
		if err != nil {
			return err
		}
		return s.mergeFits(held, p, who.User, pr, m)
	}()
	switch {
	case err == nil:
	case IsUserError(err):
		add(needOf("space", NeedBlocked, says(textos.RevisionUnionNoCabeDuena), errSaid(err), says(textos.RevisionUnionQuienCuenta), says(textos.RevisionUnionLiberaEspacio)))
	default:
		slog.WarnContext(ctx, "propuestas: no se pudo comprobar el sitio", "propuesta", pr.Number, "error", err)
		add(needOf("space", NeedMissing, says(textos.RevisionUnionNoComprobadoCabe), nil, nil, says(textos.RevisionUnionVuelveAMirar)).optional())
	}
}

// needTrunkCopy es la negativa de mergeByGraft cuando la copia en jig ya no tiene la versión revisada. Lo que no se pueda leer no
// sale: al unir se vuelve a mirar.
func (s *Service) needTrunkCopy(ctx context.Context, p store.Project, pr Proposal, who Asker, add func(MergeNeed)) {
	if !who.CanLand || pr.PendingApproval != "" {
		return
	}
	row, have, err := s.trunkRowOf(ctx, pr.ID)
	if err != nil || !have || row.ClosedAt.Valid || int(row.Rev) != pr.Rev {
		return
	}
	det, err := s.trunkDetail(ctx, p.JigdProject, row.Name)
	if err != nil || det.IsClosed() { // cerrado en jig: unir abre otro
		return
	}
	held, release, err := s.ReserveView(ctx, pr)
	if err != nil {
		return
	}
	defer release()
	bad, _, err := s.trunkDiffers(held, p, pr, row, det.Tip)
	switch {
	case IsUserError(err):
	case err == nil && len(bad) > 0:
		err = trunkMoved(row.Name, pr.Rev, bad)
	default:
		return
	}
	add(needOf("trunk_copy", NeedBlocked, says(textos.RevisionUnionCopiaNoEsRevisada), errSaid(err), lit("@"+pr.Author.Handle), says(textos.RevisionUnionSubeVersion)))
}

// maxZonePaths acota las rutas que se preguntan a jig, una a una.
const maxZonePaths = 100

// needZones avisa antes de unir de las zonas protegidas que toca: no impide unir, pero jig puede retener la unión. Los nombres solo
// los ve un miembro.
func (s *Service) needZones(ctx context.Context, p store.Project, pr Proposal, who Asker, add func(MergeNeed)) {
	z, ok := s.jig.(interface {
		ApprovalPolicy(ctx context.Context, project string) (jigd.ApprovalPolicy, error)
		ZoneFor(ctx context.Context, project, path string) (jigd.ZoneFor, error)
	})
	if !ok || !who.Member || pr.PendingApproval != "" {
		return
	}
	pol, err := z.ApprovalPolicy(ctx, p.JigdProject)
	if err != nil || !pol.Enabled || len(pol.Zones) == 0 {
		return
	}
	files, err := s.Files(ctx, pr, 0)
	var busy *tope.MemoryError
	if err != nil {
		if !errors.As(err, &busy) {
			slog.WarnContext(ctx, "propuestas: no se pudieron leer las rutas para las zonas", "propuesta", pr.Number, "error", err)
		}
		return
	}
	var zones []string
	asked := 0
	for _, f := range files {
		for _, path := range []string{f.Path, f.OldPath} {
			if path == "" || asked >= maxZonePaths {
				continue
			}
			asked++
			zf, err := z.ZoneFor(ctx, p.JigdProject, path)
			if err != nil {
				return
			}
			if !zf.Held {
				continue
			}
			for _, hit := range zf.Zones {
				zones = append(zones, hit.Zone)
			}
		}
	}
	if len(zones) == 0 {
		return
	}
	slices.Sort(zones)
	names := slices.Compact(zones)
	said := func(ctx context.Context) string {
		return textos.RevisionUnionZonasEntre.T(ctx, strings.Join(names, textos.RevisionUnionZonasSeparador.T(ctx)))
	}
	n := needOf("zone", NeedMissing, says(textos.RevisionUnionTocaZona), said, says(textos.RevisionUnionQuienZona), says(textos.RevisionUnionNadaAntes))
	add(n.optional())
}
