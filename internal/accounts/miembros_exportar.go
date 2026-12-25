package accounts

// La lista de miembros en una tabla, para la web, la API, jh y /mcp: lo que la lista ya enseña a cualquier miembro, más sus
// equipos. Sin cuentas desactivadas, como GET /members.

import (
	"context"
	"encoding/csv"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/hojacsv"
	"jighub/internal/store"
)

var memberCSVHeader = []string{"usuario", "nombre", "tipo", "rol", "desde_utc", "equipos"}

// ExportedMember es una línea de la lista descargada. Teams son los nombres cortos de sus equipos.
type ExportedMember struct {
	Handle, Name, Kind, Role string
	Joined                   time.Time
	Teams                    []string
}

// ExportMembers son los miembros que pasan el filtro. La descarga queda en la auditoría.
func (s *Service) ExportMembers(ctx context.Context, c Caller, org store.Organization, f MemberFilter) ([]ExportedMember, error) {
	if err := s.must(ctx, c, authz.OrgRead, authz.OrgRes(org.ID), &org.ID, "org", org.Slug); err != nil {
		return nil, err
	}
	if err := f.Valid(); err != nil {
		return nil, err
	}
	var out []ExportedMember
	err := s.tx(ctx, &org.ID, func(q *store.Queries) error {
		rows, err := q.ListOrgMembers(ctx, org.ID)
		if err != nil {
			return err
		}
		teams, err := q.ListTeams(ctx, org.ID)
		if err != nil {
			return err
		}
		of := map[uuid.UUID][]string{}
		for _, t := range teams {
			members, err := q.ListTeamMembers(ctx, t.ID)
			if err != nil {
				return err
			}
			for _, m := range members {
				of[m.ID] = append(of[m.ID], t.Slug)
			}
		}
		out = out[:0]
		for _, m := range rows {
			if m.DisabledAt.Valid || !f.Matches(m.Handle, m.DisplayName, m.Kind, m.Role) {
				continue
			}
			mine := of[m.UserID]
			slices.Sort(mine)
			out = append(out, ExportedMember{Handle: m.Handle, Name: m.DisplayName, Kind: m.Kind, Role: m.Role, Joined: m.CreatedAt.Time, Teams: mine})
		}
		slices.SortFunc(out, func(a, b ExportedMember) int { return strings.Compare(a.Handle, b.Handle) })
		return audit.Write(ctx, q, audit.Event{OrgID: &org.ID, Action: audit.MembersExported, ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
			Detail: map[string]any{"filas": len(out)}}.By(c.Actor))
	})
	return out, err
}

// WriteMembersCSV escribe la lista. Ninguna celda empieza como una fórmula (hojacsv.Celda).
func WriteMembersCSV(w io.Writer, rows []ExportedMember) error {
	cw := csv.NewWriter(w)
	_ = cw.Write(memberCSVHeader)
	for _, m := range rows {
		_ = cw.Write([]string{hojacsv.Celda(m.Handle), hojacsv.Celda(m.Name), m.Kind, m.Role, stamp(&m.Joined), hojacsv.Celda(strings.Join(m.Teams, "; "))})
	}
	cw.Flush()
	return cw.Error()
}
