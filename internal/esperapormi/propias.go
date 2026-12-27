package esperapormi

// Lo que solo tiene esta lista: las invitaciones sin contestar y las eliminaciones de texto que te piden confirmar, que se
// contestan en su página, y las propuestas de alguien de fuera que nadie de la casa ha contestado.

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/porrevisar"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Los motivos que no están en la cola de revisión.
const (
	KindInvite = "invitacion" // te invitaron (a ti o a un agente tuyo) y no has contestado
	KindPurge  = "borrado"    // otra persona pidió eliminar un texto y puedes confirmarlo
	// KindOutside: una propuesta de alguien de fuera a la que nadie de la casa contestó; esa persona está parada.
	KindOutside = "sin_contestar"
)

// outside son las propuestas de fuera sin contestar de los proyectos que actor mantiene: la regla es la de lo que «espera
// respuesta» (community.OutsideProposals). truncated: había más proyectos de los que se miran de una vez.
func (s Service) outside(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project) (out []porrevisar.Item, truncated bool, err error) {
	if !actor.IsHuman() || s.Community == nil {
		return nil, false, nil
	}
	var mine []uuid.UUID
	for id, p := range byID {
		if s.Authz.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p)) {
			mine = append(mine, id)
		}
	}
	if len(mine) == 0 {
		return nil, false, nil
	}
	busy, err := s.Q.ProjectsWithOutsideProposals(ctx, store.ProjectsWithOutsideProposalsParams{Projects: mine, Most: projects})
	if err != nil {
		return nil, false, err
	}
	// Los proyectos no dependen entre sí: sus consultas van juntas.
	lists := make([][]community.Awaiting, len(busy))
	reads := make([]func(context.Context) error, len(busy))
	for i, id := range busy {
		reads[i] = func(ctx context.Context) (err error) {
			lists[i], err = s.Community.OutsideProposals(ctx, actor, byID[id])
			return
		}
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return nil, false, err
	}
	for i, id := range busy {
		for _, a := range lists[i] {
			out = append(out, porrevisar.Item{Kind: KindOutside, Project: id, Number: int(a.Number), Title: claves.Redact(a.Title),
				Author: a.Author, Since: a.Since, Rev: int(a.Rev)})
		}
	}
	return out, len(busy) == projects, nil
}

// withOutside añade las de fuera a lo demás sin que nada salga dos veces: si la propuesta ya está porque te la pidieron, por
// su aprobación o por algo suyo retenido, se queda como estaba; si solo estaba porque «puedes unirla», pasa a ser esta, que
// tiene a alguien parado.
func withOutside(items, outside []porrevisar.Item) []porrevisar.Item {
	if len(outside) == 0 {
		return items
	}
	type proposal struct {
		project uuid.UUID
		number  int
	}
	taken := map[proposal]bool{}
	for _, it := range items {
		switch {
		case it.Kind == porrevisar.KindApproval:
			for _, n := range approvals.ProposalsNamed(it.Title) {
				taken[proposal{it.Project, int(n)}] = true
			}
		case it.About > 0:
			taken[proposal{it.Project, it.About}] = true
		case isProposal(it) && it.Kind != porrevisar.KindFree:
			taken[proposal{it.Project, it.Number}] = true
		}
	}
	added := map[proposal]bool{}
	for _, it := range outside {
		if k := (proposal{it.Project, it.Number}); !taken[k] {
			added[k] = true
		}
	}
	items = slices.DeleteFunc(items, func(it porrevisar.Item) bool {
		return it.Kind == porrevisar.KindFree && added[proposal{it.Project, it.Number}]
	})
	for _, it := range outside {
		if added[proposal{it.Project, it.Number}] {
			items = append(items, it)
		}
	}
	return items
}

// own son las filas de la cuenta: las invitaciones y las eliminaciones por confirmar de los proyectos `byID`.
func (s Service) own(ctx context.Context, actor authz.Actor, byID map[uuid.UUID]store.Project, account bool) ([]porrevisar.Item, error) {
	if !actor.IsHuman() {
		return nil, nil
	}
	var out []porrevisar.Item
	// Una ficha recortada a proyectos u organizaciones no ve las invitaciones a las de otros.
	if t := actor.Token; account && (t == nil || t.ProjectIDs == nil && t.OrgIDs == nil && t.Only == nil) {
		rows, err := s.Q.ListMyMemberInvites(rls.Maintenance(ctx, "invitaciones: las de quien mira, de todas las organizaciones"), actor.ID) // idioma: no
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			where := r.OrgName
			if r.ProjectName != "" {
				where += " / " + r.ProjectName
			}
			it := porrevisar.Item{Kind: KindInvite, ID: r.ID.String(), Title: where, Author: r.InvitedBy, Since: r.CreatedAt.Time, Path: "/orgs#invitaciones"}
			if time.Until(r.ExpiresAt.Time) < 10*365*24*time.Hour { // las del directorio no vencen
				it.Detail = &porrevisar.Detail{Expires: r.ExpiresAt.Time}
			}
			out = append(out, it)
		}
	}
	var ids []uuid.UUID
	for id, p := range byID {
		if s.Authz.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p)) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.Q.PurgesAskedOfMe(ctx, store.PurgesAskedOfMeParams{Projects: ids, Me: actor.ID})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out = append(out, porrevisar.Item{Kind: KindPurge, Project: r.ProjectID, ID: "eliminaciones", Title: strconv.Itoa(int(r.N)),
			Since: r.Since.Time, Path: "/eliminaciones"})
	}
	return out, nil
}
