package authz

// Cargos: lo que un dueño delega en un miembro de la organización sin hacerlo dueño. Cada cargo suma una lista escrita a mano
// de acciones de organización; ninguna da accesos, miembros ni proyectos, así que quien lo tiene no puede dar nada a nadie.

import (
	"context"
	"slices"

	"jighub/internal/store"
)

const (
	DutySecurity = "security"
	DutyBilling  = "billing"
)

// Duties son los cargos que hay, en el orden en que se enseñan.
var Duties = []string{DutySecurity, DutyBilling}

var dutyActions = map[string][]Action{
	DutySecurity: {OrgSecurityRead, OrgAudit, OrgAccessReport},
	DutyBilling:  {OrgBillingRead, OrgBilling},
}

// DutyActions es lo que suma un cargo.
func DutyActions(duty string) []Action { return slices.Clone(dutyActions[duty]) }

// fromDuty dice si un cargo le da act a la cuenta. Solo a personas: al agente le llega por quien responde por él
// (marcados.go), que es quien tiene el cargo. Quien llama ya vio que es de la organización.
func (a *Authorizer) fromDuty(ctx context.Context, actor Actor, act Action, res Resource) (bool, error) {
	if actor.IsAnonymous() || !actor.IsHuman() {
		return false, nil
	}
	var with []string
	for duty, acts := range dutyActions {
		if slices.Contains(acts, act) {
			with = append(with, duty)
		}
	}
	if len(with) == 0 {
		return false, nil
	}
	mine, err := a.q.ListMemberDuties(ctx, store.ListMemberDutiesParams{OrgID: res.OrgID, UserID: actor.ID})
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(mine, func(d string) bool { return slices.Contains(with, d) }), nil
}
