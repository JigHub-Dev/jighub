package web

import (
	"encoding/json"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
)

// Zonas protegidas legibles: en la ficha de un cambio (nombre, patrones, quién aprobó) y en la vista de archivo (nota de
// zona). Qué es cada cosa en jig: `server_saw.zones` son las zonas con comprobación propia que el servidor corrió al unir
// (`{command: <nombre de la zona>, duration_ms}`), `server_saw.approval` es el resumen de la aprobación por la que entró
// el cambio (con las razones de zona y los patrones) y `server_saw.approved_by` quien la decidió.

// zoneRows junta las zonas de la ficha de un cambio. pol (puede ser nil) pone los patrones a las zonas que solo traen
// nombre. Sin zonas ni aprobación devuelve nil, nil.
func zoneRows(show jigd.Show, pol *jigd.ApprovalPolicy) ([]vbase.ZoneRow, *vbase.ChangeApproval) {
	var rows []vbase.ZoneRow
	idx := map[string]int{}
	row := func(name string) *vbase.ZoneRow {
		if i, ok := idx[name]; ok {
			return &rows[i]
		}
		idx[name] = len(rows)
		rows = append(rows, vbase.ZoneRow{Name: name})
		return &rows[len(rows)-1]
	}
	var appr *vbase.ChangeApproval
	var a jigd.Approval
	if raw := show.ServerSaw.Approval; len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &a) == nil && a.ID != "" {
		appr = &vbase.ChangeApproval{ID: a.ID, Why: a.Why()}
		for _, r := range a.Reasons {
			if r.Kind != "zone" || r.Zone == "" {
				continue
			}
			z := row(r.Zone)
			z.Patterns = appendNew(z.Patterns, r.Rule...)
			z.Matched = appendNew(z.Matched, r.MatchedPaths...)
			z.More += r.Omitted
		}
		if d := a.Decision; d != nil {
			appr.By, appr.Reason = vbase.FirstNonEmpty(d.Human, d.By), d.Reason
			if d.Time > 0 {
				appr.At = time.UnixMilli(d.Time)
			}
		}
	}
	var by string
	if raw := show.ServerSaw.ApprovedBy; len(raw) > 0 && json.Unmarshal(raw, &by) == nil && by != "" {
		if appr == nil {
			appr = &vbase.ChangeApproval{}
		}
		appr.By = vbase.FirstNonEmpty(by, appr.By)
	}
	var ran []struct {
		Command    string `json:"command"`
		DurationMs int64  `json:"duration_ms"`
	}
	if raw := show.ServerSaw.Zones; len(raw) > 0 && json.Unmarshal(raw, &ran) == nil {
		for _, c := range ran {
			if c.Command != "" {
				z := row(c.Command)
				z.Checked, z.CheckMs = true, c.DurationMs
			}
		}
	}
	if pol != nil {
		for i := range rows {
			if len(rows[i].Patterns) > 0 {
				continue
			}
			for _, z := range pol.Zones {
				if z.Name == rows[i].Name {
					rows[i].Patterns = append([]string(nil), z.Paths...)
				}
			}
		}
	}
	return rows, appr
}

func appendNew(dst []string, add ...string) []string {
	for _, a := range add {
		seen := false
		for _, d := range dst {
			if d == a {
				seen = true
				break
			}
		}
		if !seen {
			dst = append(dst, a)
		}
	}
	return dst
}
