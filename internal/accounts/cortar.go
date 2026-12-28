package accounts

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Cortar el acceso de una cuenta (docs/CUENTAS-Y-PERMISOS.md, «Salir, ser expulsada o desactivada»). authz ya niega en cada
// petición lo que no toca; esto revoca además lo que quedó guardado fuera, para que no reviva si la cuenta vuelve.

// Cut es qué se le corta a quién.
type Cut struct {
	User uuid.UUID
	// By es quién lo decide; nil: nadie con cuenta (SCIM).
	By *uuid.UUID
	// Org es la organización de la que sale. nil: en toda la instalación (desactivar, suspender, borrar).
	Org    *uuid.UUID
	Reason string
	// KeepDirectRoles: con Org, la cuenta conserva sus accesos directos a proyectos (pasa a colaboradora externa); sus agentes no.
	KeepDirectRoles bool
	// Stop es el motivo que queda en las tareas que se paran porque la cuenta deja de estar activa (una de StoppedRunDetails);
	// vacío, el corte no para tareas. StopAgents es el de las tareas de los agentes a su cargo, si es otro.
	Stop, StopAgents string
}

// CutDone es lo que se cortó.
type CutDone struct {
	// Tokens y Grants cuentan lo que perdió acceso: lo revocado y, al salir de una organización, lo que sigue vivo sin ella.
	Sessions, Tokens, Grants, Invitations, ScimTokens, ProjectRoles, CIPolicies int64
	// Solo al salir de una organización, para el aviso a la persona (noticeCut). No van a la auditoría de la organización:
	// que algo siga valiendo en otra parte no es asunto suyo.
	TokensRevoked, TokensTrimmed []string
	GrantsTrimmed                int64
	// scoped: el corte fue en una sola organización. kept: la cuenta sigue en sus proyectos como colaboradora externa.
	scoped, kept bool
	// Runners revocados: hay que avisar a jigd (Service.NotifyRevokedRunners) cuando la transacción esté hecha.
	Runners []uuid.UUID
	// Runs son las tareas a las que se pidió parar; con ellas se llama a OnRunsStopped tras confirmar.
	Runs []uuid.UUID
}

// detail añade a un evento de auditoría las cuentas de lo cortado, sin identificadores. Al salir de una organización son
// «cortados»: se revocaron o perdieron lo de ella. Separarlos le contaría a la organización que valían también en otra.
func (d CutDone) detail(into map[string]any) map[string]any {
	tokens, grants := "tokens_revocados", "autorizaciones_revocadas"
	if d.scoped {
		tokens, grants = "tokens_cortados", "autorizaciones_cortadas"
	}
	into["sesiones_cerradas"], into[tokens] = d.Sessions, d.Tokens
	for k, n := range map[string]int64{grants: d.Grants, "runners_revocados": int64(len(d.Runners)),
		"invitaciones_anuladas": d.Invitations, "tokens_scim_revocados": d.ScimTokens, "accesos_a_proyectos_quitados": d.ProjectRoles,
		"politicas_ci_caducadas": d.CIPolicies, "tareas_paradas": int64(len(d.Runs))} {
		if n > 0 {
			into[k] = n
		}
	}
	return into
}

// RevokeAccess corta, dentro de la transacción de q, lo que la cuenta y los agentes de los que responde tienen para actuar.
// No borra cuentas ni trabajo. Con Org nil, q tiene que ver todas las organizaciones (rls.Maintenance).
//
//   - Org nil: sesiones, códigos de autorización, tokens largos (también los que ella emitió para otras cuentas),
//     autorizaciones (también las que aprobó) con sus tokens, runners, invitaciones pendientes y tokens SCIM que creó.
//   - Org no nil: sus equipos y accesos a proyectos y los de sus agentes (que además salen de la organización), lo de esa
//     organización en el alcance de sus tokens y autorizaciones (se revocan solo los que se quedarían sin alcance, porque
//     una lista vacía significa «todo»), enteros los que emitió o aprobó para agentes de la organización, los códigos sin
//     canjear que la nombran, sus runners, invitaciones y tokens SCIM de allí. La pertenencia de la propia cuenta la quita
//     quien llama.
func RevokeAccess(ctx context.Context, q *store.Queries, c Cut) (CutDone, error) {
	d := CutDone{scoped: c.Org != nil}
	ids, err := q.CortarCuentas(ctx, c.User)
	if err != nil {
		return d, err
	}
	// Los runners antes que sus autorizaciones y sus tokens: es el orden en que los toma quien refresca (oauth.sql).
	if d.Runners, err = q.CortarRunners(ctx, store.CortarRunnersParams{Revoker: c.By, Reason: c.Reason, UserID: c.User, OrgID: c.Org}); err != nil {
		return d, err
	}
	var grants []uuid.UUID
	if c.Org == nil {
		if err = q.DeleteRecoveryEmailCodesOfUser(ctx, c.User); err != nil {
			return d, err
		}
		if d.Sessions, err = q.CortarSesiones(ctx, ids); err != nil {
			return d, err
		}
		if err = q.CortarCodigos(ctx, ids); err != nil {
			return d, err
		}
		if d.Tokens, err = q.CortarTokens(ctx, store.CortarTokensParams{Revoker: c.By, Ids: ids, UserID: c.User}); err != nil {
			return d, err
		}
		if grants, err = q.CortarAutorizaciones(ctx, store.CortarAutorizacionesParams{Revoker: c.By, Reason: c.Reason, Ids: ids, UserID: c.User}); err != nil {
			return d, err
		}
	} else {
		org := *c.Org
		if err = q.CortarEquiposEnOrg(ctx, store.CortarEquiposEnOrgParams{OrgID: org, Ids: ids}); err != nil {
			return d, err
		}
		roles := ids
		if c.KeepDirectRoles {
			d.kept = true
			roles = slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool { return id == c.User })
		}
		if d.ProjectRoles, err = q.CortarRolesEnOrg(ctx, store.CortarRolesEnOrgParams{OrgID: org, Ids: roles}); err != nil {
			return d, err
		}
		if err = q.CortarAgentesDeOrg(ctx, store.CortarAgentesDeOrgParams{OrgID: org, Ids: ids, UserID: c.User}); err != nil {
			return d, err
		}
		toks, err := q.CortarTokensEnOrg(ctx, store.CortarTokensEnOrgParams{Revoker: c.By, UserID: c.User, OrgID: org, Ids: ids})
		if err != nil {
			return d, err
		}
		d.Tokens = int64(len(toks))
		for _, t := range toks {
			if t.Revocado {
				d.TokensRevoked = append(d.TokensRevoked, t.Name)
			} else {
				d.TokensTrimmed = append(d.TokensTrimmed, t.Name)
			}
		}
		// Los códigos antes que las autorizaciones: si uno se está canjeando ahora, se espera y se recorta lo que salga.
		if err = q.CortarCodigosEnOrg(ctx, store.CortarCodigosEnOrgParams{Ids: ids, OrgID: org}); err != nil {
			return d, err
		}
		cut, err := q.CortarAutorizacionesEnOrg(ctx, store.CortarAutorizacionesEnOrgParams{Revoker: c.By, Reason: c.Reason, UserID: c.User, OrgID: org, Ids: ids})
		if err != nil {
			return d, err
		}
		for _, g := range cut {
			if g.Revocada {
				grants = append(grants, g.ID)
			} else {
				d.GrantsTrimmed++ // sus tokens siguen: el alcance se lee de la autorización en cada uso
			}
		}
	}
	if len(d.Runners) > 0 {
		of, err := q.CortarSesionesDeRunners(ctx, store.CortarSesionesDeRunnersParams{Revoker: c.By, Reason: c.Reason, Runners: d.Runners})
		if err != nil {
			return d, err
		}
		grants = append(grants, of...)
	}
	d.Grants = int64(len(grants)) + d.GrantsTrimmed
	if len(grants) > 0 {
		if err = q.CortarTokensDeAutorizaciones(ctx, grants); err != nil {
			return d, err
		}
	}
	if d.Invitations, err = q.CortarInvitaciones(ctx, store.CortarInvitacionesParams{UserID: c.User, OrgID: c.Org}); err != nil {
		return d, err
	}
	if d.ScimTokens, err = q.CortarTokensScim(ctx, store.CortarTokensScimParams{Revoker: c.By, UserID: c.User, OrgID: c.Org}); err != nil {
		return d, err
	}
	if d.CIPolicies, err = q.CortarPoliticasCI(ctx, store.CortarPoliticasCIParams{UserID: c.User, Ids: ids, OrgID: c.Org}); err != nil {
		return d, err
	}
	d.Runs, err = stopTasks(ctx, q, c, ids)
	return d, err
}

// tells dice si hay que avisar: se cortó algo que la persona tenía guardado, o la sacan siendo dueña. El cargo solo se tiene
// habiéndolo aceptado (offerOwner), así que nadie puede usar este aviso para escribirle a quien no lo pidió.
func (d CutDone) tells(selfLeave, wasOwner bool) bool {
	return d.Tokens+d.Grants+int64(len(d.Runners))+d.ScimTokens > 0 || wasOwner && !selfLeave
}

// noticeCut anota lo que la cuenta perdió al salir de una organización; de ahí sale su aviso de seguridad. La línea no es de
// ninguna organización (lleva nombres de tokens que pueden valer en otras) ni dice quién la sacó ni desde dónde: eso queda en
// la auditoría de la organización. Si no perdió nada guardado ni era dueña no hay aviso: cualquiera podría sumar a una
// persona a su organización y sacarla para mandarle un correo de seguridad y gastarle el cupo del día.
func noticeCut(ctx context.Context, q *store.Queries, org store.Organization, handle string, selfLeave, wasOwner bool, d CutDone) error {
	if !d.tells(selfLeave, wasOwner) {
		return nil
	}
	return audit.Write(ctx, q, audit.Event{Action: audit.AccessCut, ResourceKind: "user", ResourceID: handle, Detail: map[string]any{
		"organización": org.Slug, "propia": selfLeave, "externo": d.kept, "tokens_revocados": d.TokensRevoked, "tokens_recortados": d.TokensTrimmed, // idioma: no, auditoría
		"autorizaciones_revocadas": d.Grants - d.GrantsTrimmed, "autorizaciones_recortadas": d.GrantsTrimmed, "runners_revocados": len(d.Runners),
		"scim_revocados": d.ScimTokens}})
}

// cutEverywhere es el contexto de una transacción que corta en toda la instalación.
func cutEverywhere(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "cortar el acceso de una cuenta toca todas sus organizaciones; cada consulta filtra por sus ids") // idioma: no, registro
}

// NotifyRevokedRunners avisa a jigd de los runners revocados. Se llama después de la transacción.
func (s *Service) NotifyRevokedRunners(ctx context.Context, runners []uuid.UUID, reason string) {
	if s.RunnerRevoked == nil {
		return
	}
	for _, id := range runners {
		s.RunnerRevoked(context.WithoutCancel(ctx), id, reason)
	}
}
