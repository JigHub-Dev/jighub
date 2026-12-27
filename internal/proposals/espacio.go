package proposals

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/espacio"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Space es el tope de espacio por dueño (*espacio.Service).
type Space interface {
	Enforced() bool
	OwnerOf(ctx context.Context, org uuid.UUID) (espacio.Owner, error)
	Balance(ctx context.Context, o espacio.Owner, add int64, then func(context.Context, store.Querier) error) (espacio.State, error)
	Measure(ctx context.Context, o espacio.Owner) (espacio.State, error)
}

// payer es quién paga el contenido de una versión: una persona o una organización, nunca las dos.
type payer struct {
	user, org *uuid.UUID
	other     bool // no es quien actúa: un rechazo no le cuenta cuánto ocupa el otro
}

// payerOfResave es quien paga volver a guardar la versión actual (poner al día, aplicar una sugerencia): quien propuso, si la
// versión es suya, así quien mantiene no se la carga; si la subió otra persona, quien pide guardarla, así a quien solo subió
// no se le carga más. En las versiones viejas sin anotar paga quien propuso.
func (s *Service) payerOfResave(ctx context.Context, p store.Project, cur Proposal, actor payer) (payer, error) {
	rev, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: cur.ID, Rev: int32(cur.Rev)})
	if err != nil {
		return payer{}, err
	}
	author, err := s.q.GetUser(ctx, cur.Author.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return actor, nil // la cuenta ya no existe
	}
	if err != nil {
		return payer{}, err
	}
	own := payerOf(p, author)
	unmarked := rev.ChargedUser == nil && rev.ChargedOrg == nil
	if !unmarked && !own.same(payer{user: rev.ChargedUser, org: rev.ChargedOrg}) {
		return actor, nil
	}
	own.other = !own.same(actor)
	return own, nil
}

// key nombra la cuenta que paga.
func (a payer) key() string {
	if a.user != nil {
		return "u:" + a.user.String()
	}
	if a.org != nil {
		return "o:" + a.org.String()
	}
	return ""
}

func (a payer) same(b payer) bool {
	eq := func(x, y *uuid.UUID) bool { return x == nil && y == nil || x != nil && y != nil && *x == *y }
	return eq(a.user, b.user) && eq(a.org, b.org)
}

// markReused marca los archivos que quien paga ya paga idénticos en esta propuesta: se guardan y no se le cobran otra vez. Con
// tope: lo guardado sin cobrar nunca pasa de lo cobrado, así una cuenta no ocupa en disco más del doble de lo que paga.
func (s *Service) markReused(ctx context.Context, proposal uuid.UUID, pay payer, changes []Change) error {
	rows, err := s.q.ListChargedChanges(rls.Maintenance(ctx, "propuestas: lo que ya paga una cuenta, aunque el proyecto sea ajeno"), // idioma: no (motivo de RLS)
		store.ListChargedChangesParams{ProposalID: proposal, PersonID: pay.user, OrgID: pay.org})
	if err != nil {
		return err
	}
	var charged, free int64
	paid := map[[5]string]bool{}
	for _, r := range rows {
		if r.Reused {
			free += r.Bytes
			continue
		}
		charged += r.Bytes
		paid[[5]string{r.Path, r.OldPath, r.Op, r.BaseHash, r.NewHash}] = true
	}
	key := func(c Change) [5]string { return [5]string{c.Path, c.OldPath, c.Op, c.BaseHash, c.NewHash} }
	// Primero lo nuevo de esta versión, que se cobra y cuenta para el tope; luego lo repetido.
	for _, c := range changes {
		if !paid[key(c)] {
			charged += changeBytes(c)
		}
	}
	for i, c := range changes {
		switch n := changeBytes(c); {
		case !paid[key(c)]:
		case free+n <= charged:
			changes[i].reused, free = true, free+n
		default:
			charged += n
		}
	}
	return nil
}

// payerOf es quien sube; de un agente, su responsable, y si no tiene (el proyecto lo admite) el dueño del proyecto. Lo que se
// propone en un proyecto ajeno no gasta el espacio de ese proyecto ni se libra del propio.
func payerOf(p store.Project, u store.User) payer {
	switch {
	case u.Kind != "agent":
		return payer{user: &u.ID}
	case u.ResponsibleUserID != nil:
		return payer{user: u.ResponsibleUserID}
	case u.ResponsibleOrgID != nil:
		return payer{org: u.ResponsibleOrgID}
	}
	return payer{org: &p.OrgID}
}

func changeBytes(c Change) int64 {
	return int64(len(c.Path) + len(c.OldPath) + len(c.content) + len(c.Diff))
}

// storedBytes es lo que se cobra por una versión: ruta, contenido y diff de cada archivo que no estuviera ya pagado.
func storedBytes(changes []Change) int64 {
	var n int64
	for _, c := range changes {
		if !c.reused {
			n += changeBytes(c)
		}
	}
	return n
}

// owner es el dueño de espacio de quien paga.
func (s *Service) owner(ctx context.Context, pay payer) (espacio.Owner, error) {
	if pay.user != nil {
		return espacio.Person(*pay.user), nil
	}
	return s.Space.OwnerOf(ctx, *pay.org)
}

// CheckRoom dice, antes de recibir el contenido, si a quien pagará la propuesta de u en p le caben bytes. No aparta nada: al
// guardar la versión se vuelve a comprobar (keep). Devuelve *quota.Exceeded si no cabe.
func (s *Service) CheckRoom(ctx context.Context, p store.Project, u store.User, bytes int64) error {
	if s.Space == nil || !s.Space.Enforced() {
		return nil
	}
	o, err := s.owner(ctx, payerOf(p, u))
	if err != nil {
		return err
	}
	_, err = s.Space.Balance(ctx, o, max(bytes, 1), nil)
	return err
}

// keep corre write en una transacción solo si al que paga le cabe la versión. Con tope, el dueño queda bloqueado mientras se
// escribe: dos versiones a la vez no se quedan con el mismo hueco.
func (s *Service) keep(ctx context.Context, pay payer, note string, changes []Change, write func(ctx context.Context, q store.Querier) error) error {
	// La transacción espera candados de la base (el del espacio del dueño, el de los topes) con la memoria de la petición
	// apartada: tiene plazo.
	bounded, cancel := context.WithTimeout(ctx, lockedTimeout)
	defer cancel()
	return busyAfter(ctx, bounded, s.keepBounded(bounded, pay, note, changes, write))
}

// lockedTimeout es lo más que dura una transacción que espera candados con memoria apartada.
var lockedTimeout = 20 * time.Second

// busyAfter convierte el fallo por plazo vencido en el 503 de «servidor ocupado».
func busyAfter(ctx, bounded context.Context, err error) error {
	if err != nil && ctx.Err() == nil && bounded.Err() != nil {
		return &tope.MemoryError{}
	}
	return err
}

func (s *Service) keepBounded(ctx context.Context, pay payer, note string, changes []Change, write func(ctx context.Context, q store.Querier) error) error {
	if s.Space == nil || !s.Space.Enforced() {
		// Con mantenimiento: los topes de una cuenta (topes.go) suman versiones de varias organizaciones.
		return s.inTx(rls.Maintenance(ctx, "propuestas: los topes de una cuenta suman varias organizaciones"), write) // idioma: no (motivo de RLS)
	}
	owner, err := s.owner(ctx, pay)
	if err != nil {
		return err
	}
	add := max(int64(len(note))+storedBytes(changes), 1)
	st, err := s.Space.Balance(ctx, owner, add, write)
	var full *quota.Exceeded
	switch {
	case errors.As(err, &full) && full.Installation:
		return diTexto(textos.RevisionUnionEspacioVersionLleno)
	case errors.As(err, &full) && pay.other:
		return diTexto(textos.RevisionUnionEspacioOtraCuenta)
	case errors.As(err, &full):
		// El detalle de las subidas, solo sobre el espacio propio.
		var uploads int64
		if pay.user != nil {
			uploads = st.Uploads()
		}
		used, limit := int64(full.Used)<<20, int64(full.Limit)<<20
		return decir(func(c context.Context) string {
			how := quota.UsesText(c, full.Uses)
			if how == "" {
				how = textos.RevisionUnionEspacioSalida.T(c)
			}
			msg := textos.RevisionUnionEspacioNoCabe.T(c, quotaSize(c, add), quotaSize(c, used), quotaSize(c, limit)) + " " + how
			if uploads > 0 {
				msg += " " + textos.RevisionUnionSubidasNota.T(c, quotaSize(c, uploads)) + " " + textos.RevisionUnionSubidasRegla.T(c)
			}
			return msg
		})
	case errors.Is(err, espacio.ErrUnmeasured):
		return diTexto(textos.RevisionUnionEspacioSinMedir)
	}
	return err
}

// quotaSize es quota.Size con el decimal del idioma de ctx.
func quotaSize(ctx context.Context, n int64) string {
	if idioma.Actual(ctx) == idioma.ES {
		return quota.Size(n)
	}
	return strings.Replace(quota.Size(n), ",", ".", 1)
}

// mergeFitsWait es lo que «Unir» espera a saber si cabe: jig contesta cuánto ocupa cada proyecto del dueño.
const mergeFitsWait = 5 * time.Second

// mergeFits rechaza «Unir» si al dueño del proyecto no le cabe lo que la unión le añade, con el aviso de las demás escrituras. Se
// llama antes de mandar nada a jig, y no abre ninguna transacción. Quien llama tiene los cerrojos de la propuesta: la medida tiene
// plazo corto, y si vence es «no se sabe» (espacio.ErrUnmeasured).
func (s *Service) mergeFits(ctx context.Context, p store.Project, merger store.User, pr Proposal, m mergePlan) error {
	// Lo que solo borra no pide sitio: liberar nunca se frena (como escritura.Service.Land).
	writes := slices.ContainsFunc(m.items, func(it planItem) bool { return it.action == actWrite })
	if s.Space == nil || !s.Space.Enforced() || !writes {
		return nil
	}
	owner, err := s.Space.OwnerOf(ctx, p.OrgID)
	if err != nil {
		return err
	}
	bounded, cancel := context.WithTimeout(ctx, mergeFitsWait)
	defer cancel()
	st, err := s.Space.Measure(bounded, owner)
	switch {
	case errors.Is(err, espacio.ErrUnmeasured), err != nil && ctx.Err() == nil && bounded.Err() != nil:
		return diTexto(textos.RevisionUnionEspacioSinMedir)
	case err != nil:
		return err
	case st.Unlimited():
		return nil
	}
	need, err := s.mergeAdds(ctx, owner, st, pr, m)
	if err != nil {
		return err
	}
	if st.Limit == nil || st.Used()+need <= *st.Limit {
		if st.InstallationFull(need) {
			return diTexto(textos.RevisionUnionNoEntroLleno)
		}
		return nil
	}
	var why string
	if s.Explain != nil {
		why = s.Explain(idioma.Con(bounded, "es"), p.OrgID, merger.ID)
	}
	org, who := p.OrgID, merger.ID
	return decir(func(c context.Context) string {
		said := why
		if said != "" && idioma.Actual(c) != idioma.ES {
			said = s.Explain(c, org, who)
		}
		return textos.RevisionUnionNoEntro.T(c, cmp.Or(said, textos.RevisionUnionSinEspacioDuena.T(c)))
	})
}

// mergeAdds es lo que unir pr añade a lo que cuenta en el espacio de owner: lo que entra al proyecto (nada si el tronco de la
// propuesta ya tiene esta versión: jig ya la cuenta) menos lo que, si además lo paga owner, deja de contar. Al menos 1: en el tope
// no entra nada.
func (s *Service) mergeAdds(ctx context.Context, owner espacio.Owner, st espacio.State, pr Proposal, m mergePlan) (int64, error) {
	var enters int64
	row, ok, err := s.trunkRowOf(ctx, pr.ID)
	if err != nil {
		return 0, err
	}
	if !ok || row.ClosedAt.Valid || int(row.Rev) != pr.Rev {
		for _, it := range m.items {
			if it.action == actWrite {
				enters += int64(len(it.content))
			}
		}
	}
	rev, err := s.q.GetProposalRevision(ctx, store.GetProposalRevisionParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
	if err != nil {
		return 0, err
	}
	if rev.ChargedUser != nil || rev.ChargedOrg != nil {
		pays, err := s.owner(ctx, payer{user: rev.ChargedUser, org: rev.ChargedOrg})
		if err != nil {
			return 0, err
		}
		if pays == owner {
			content, err := s.q.SumRevisionContent(ctx, rev.ID)
			if err != nil {
				return 0, err
			}
			enters -= min(content, max(st.ExemptMax-st.Other.Exempt, 0))
		}
	}
	return max(enters, 1), nil
}
