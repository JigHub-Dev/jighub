package approvals

import (
	"context"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/store"
)

// Landed es un @N de principal ya entrado, con lo que jig guarda de él como texto.
type Landed struct {
	Tx           uint64
	Agent, Human string
	Motive       string
	LandedMs     int64
}

// noApproval no es el id de ninguna aprobación: con él ListProposalContributors busca solo por número de propuesta.
const noApproval = "-"

// OwnLanded es Standing.Own para un @N ya entrado: actor lo escribió, por sí o por un agente suyo (del que responde o que lanzó), o
// puso algo en él (sugerencias, ediciones, versiones de su propuesta o lo traído de otro proyecto). Quien solo lo unió no cuenta.
// Es la norma de «nadie da el visto bueno a lo suyo» de la revisión posterior.
func (s *Service) OwnLanded(ctx context.Context, p store.Project, actor authz.Actor, c Landed) (bool, error) {
	// La cuenta que consta como autora (la registró jighub, su token o un vínculo) y la que lo entró.
	who, err := autoria.DeCambio(ctx, s.Q, p.ID, c.Tx)
	if err != nil {
		return false, err
	}
	// De un cambio delegado (unir una propuesta, aplicar la sugerencia de otro) jig guarda como agente a quien lo entró y como
	// persona a quien lo escribió. Solo si consta por cuenta que son distintos deja de contar el agente.
	delegated := who.Autor != nil && who.Unio != nil && *who.Autor != *who.Unio
	var st Standing
	var held Span
	if c.LandedMs > 0 {
		held = SpanOf(c.LandedMs, c.LandedMs)
	}
	if c.Agent != "" && !delegated {
		if err := s.standingOf(ctx, p, actor, c.Agent, &st, held, proof{at: c.LandedMs}); err != nil {
			return false, err
		}
	}
	if c.Human != "" && (c.Human != c.Agent || delegated) {
		if err := s.standingOf(ctx, p, actor, c.Human, &st, Span{}, proof{at: c.LandedMs}); err != nil {
			return false, err
		}
	}
	if st.Own {
		return true, nil
	}
	names := map[string]bool{} // true: el nombre lo anotó jighub desde una cuenta
	for _, name := range Editors(c.Motive) {
		names[name] = false
	}
	if who.Autor != nil {
		names["user:"+who.Autor.String()] = true // tenga hoy el nombre que tenga
	}
	merged, err := s.Q.ListMergedProposalContributors(ctx, store.ListMergedProposalContributorsParams{ProjectID: p.ID, After: int64(c.Tx) - 1, Upto: int64(c.Tx)})
	if err != nil {
		return false, err
	}
	for _, r := range merged {
		addProposal(names, r.ByName, r.Note, r.Contributors)
	}
	// Sin `merged_tx` todavía (la retuvo una zona, o no se pudo marcar), la propuesta se reconoce por el motivo que pone jighub.
	if numbers := proposalNumbers(c.Motive); len(numbers) > 0 {
		named, err := s.Q.ListProposalContributors(ctx, store.ListProposalContributorsParams{ProjectID: p.ID, Approval: noApproval, Numbers: numbers})
		if err != nil {
			return false, err
		}
		for _, r := range named {
			addProposal(names, r.ByName, r.Note, r.Contributors)
		}
	}
	pulled, err := s.Q.ListUpstreamContributorsByTx(ctx, store.ListUpstreamContributorsByTxParams{ProjectID: p.ID, Tx: int64(c.Tx), Motive: c.Motive})
	if err != nil {
		return false, err
	}
	for _, list := range pulled {
		for _, name := range list {
			names[name] = true
		}
	}
	err = s.addNames(ctx, p, actor, names, c.LandedMs, &st)
	return st.Own, err
}
