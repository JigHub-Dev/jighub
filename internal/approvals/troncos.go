package approvals

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Lo retenido en un tronco que no es principal. jig numera las aprobaciones por tronco (cada uno tiene su A1) y `approvals`,
// `approval`, `approve` y `reject` toman `trunk`. Quien llama a Service lo fija en ctx con jigd.WithTrunk; sin él es principal.

// Held es una aprobación y el tronco donde espera; Trunk vacío es principal.
type Held struct {
	jigd.Approval
	Trunk string
}

// Subject distingue una aprobación entre troncos (avisos, auditoría, identificadores de la página): «A3» en principal y «v1:A3» en
// los demás.
func Subject(trunk, id string) string {
	if trunk == "" || trunk == jigd.Principal {
		return id
	}
	return trunk + ":" + id
}

// OpenTrunks son los troncos abiertos que no son principal. En uno cerrado jig no deja decidir nada.
func OpenTrunks(ctx context.Context, jd *jigd.Client, project string) ([]string, error) {
	res, err := jd.Trunks(jigd.WithTrunk(ctx, ""), project)
	var je *jigd.Error
	if errors.As(err, &je) && je.Code == jigd.CodeOutdated {
		return nil, nil // un jigd sin varios troncos no retiene nada en otro
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, t := range res.Trunks {
		if t.Name != jigd.Principal && !t.IsClosed() {
			out = append(out, t.Name)
		}
	}
	return out, nil
}

// Others son las aprobaciones de los troncos abiertos que no son principal. Con un jigd que no las lista juntas se pregunta tronco a
// tronco.
func Others(ctx context.Context, jd *jigd.Client, project string) ([]Held, error) {
	if jd.ApprovalsAcrossTrunks(ctx) {
		return acrossTrunks(ctx, jd, project)
	}
	names, err := OpenTrunks(ctx, jd, project)
	if err != nil {
		return nil, err
	}
	var out []Held
	for _, name := range names {
		list, err := jd.Approvals(jigd.WithTrunk(ctx, name), project)
		if err != nil {
			return nil, err
		}
		for _, a := range list {
			out = append(out, Held{Approval: a, Trunk: name})
		}
	}
	return out, nil
}

// errWaitingCut acompaña a una lista a la que le falta algo de lo que espera: quien avisa no debe cerrar nada con ella.
var errWaitingCut = errors.New("hay más cambios esperando de los que caben en una lectura")

// acrossTrunks lo pide en dos llamadas: lo que espera (`state: "open"`, para que las decididas no empujen fuera una pendiente vieja)
// y lo último decidido, que la web lista y los avisos necesitan para contar cómo acabó.
func acrossTrunks(ctx context.Context, jd *jigd.Client, project string) ([]Held, error) {
	waiting, err := jd.ApprovalsEveryTrunk(ctx, project, "open")
	if err != nil {
		return nil, err
	}
	recent, err := jd.ApprovalsEveryTrunk(ctx, project, "")
	if err != nil {
		return nil, err
	}
	var out []Held
	seen := map[string]bool{}
	// recent va primero: si algo se decidió entre las dos lecturas, vale lo último.
	for _, a := range slices.Concat(recent.Approvals, waiting.Approvals) {
		subject := Subject(a.Trunk, a.ID)
		if a.Trunk == "" || a.Trunk == jigd.Principal || seen[subject] {
			continue
		}
		seen[subject] = true
		out = append(out, Held{Approval: a.Approval, Trunk: a.Trunk})
	}
	if waiting.Truncated {
		return out, errWaitingCut
	}
	return out, nil
}

// onTrunk añade al detalle de la auditoría el tronco, si no es principal.
func onTrunk(ctx context.Context, detail map[string]any) map[string]any {
	if trunk := jigd.TrunkOf(ctx); trunk != "" {
		detail["tronco"] = trunk
	}
	return detail
}

// injertoRE es lo que jig añade al final del motivo de un `graft`: de qué cambios sale lo retenido.
var injertoRE = regexp.MustCompile(`\(injerto de (?:([^ ()@]+))?@([0-9]{1,9})(?:\.\.(?:[^ ()@]+)?@?([0-9]{1,9}))?\)$`)

// maxGrafted es cuántos cambios de un rango injertado se miran; con más, no se decide desde jighub.
const maxGrafted = 100

var errGraftTooLong = errors.New("el injerto lleva demasiados cambios para saber quién puso algo en ellos: decídelo con jig")

// grafted marca como propio el injerto de un cambio en el que actor puso algo: el @N de origen es parte de lo retenido, aunque
// quien lo llevó sea otra persona. Los nombres se suman a names.
func (s *Service) grafted(ctx context.Context, p store.Project, actor authz.Actor, a jigd.Approval, names map[string]bool, st *Standing) error {
	m := injertoRE.FindStringSubmatch(a.Motive)
	if m == nil {
		return nil
	}
	source := m[1]
	if source == jigd.Principal {
		source = ""
	}
	from, _ := strconv.ParseUint(m[2], 10, 64)
	to := from
	if m[3] != "" {
		to, _ = strconv.ParseUint(m[3], 10, 64)
	}
	if to >= from+maxGrafted {
		return errGraftTooLong
	}
	if s.JD == nil {
		return errors.New("no se puede saber de qué cambio sale el injerto") // ante la duda, no se decide
	}
	// false: lo dice jig; si jighub ya lo anotó desde una cuenta (true), se queda así.
	add := func(name string) {
		if _, known := names[name]; !known && name != "" {
			names[name] = false
		}
	}
	sctx := jigd.WithTrunk(ctx, source)
	for tx := from; tx <= to; tx++ {
		sh, err := s.JD.Show(sctx, p.JigdProject, tx)
		if err != nil {
			return err
		}
		add(sh.Agent)
		if sh.Human != nil {
			add(*sh.Human)
		}
		for _, name := range Editors(sh.Motive) {
			add(name)
		}
		if source != "" {
			continue
		}
		// De principal, además, lo que jighub sabe por cuenta: el autor, quien lo unió y la propuesta de la que salió.
		c, err := autoria.DeCambio(ctx, s.Q, p.ID, tx)
		if err != nil {
			return err
		}
		if c.Autor != nil && *c.Autor == actor.ID || c.Unio != nil && *c.Unio == actor.ID {
			st.Own, st.Proven = true, true
		}
		if numbers := proposalNumbers(sh.Motive); len(numbers) > 0 {
			rows, err := s.Q.ListProposalContributors(ctx, store.ListProposalContributorsParams{ProjectID: p.ID, Approval: noApproval, Numbers: numbers, Motive: noApproval})
			if err != nil {
				return err
			}
			for _, r := range rows {
				addProposal(names, r.ByName, r.Note, r.Contributors)
			}
		}
	}
	return nil
}
