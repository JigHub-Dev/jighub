package web

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Zonas protegidas legibles: en la ficha de un cambio (nombre, patrones, quién aprobó) y en la vista de archivo (nota de
// zona). Qué es cada cosa en jig: `server_saw.zones` son las zonas con comprobación propia que el servidor corrió al unir
// (`{command: <nombre de la zona>, duration_ms}`), `server_saw.approval` es el resumen de la aprobación por la que entró
// el cambio (con las razones de zona y los patrones) y `server_saw.approved_by` quien la decidió.

// ZoneRow es una zona protegida que tocó un cambio.
type ZoneRow struct {
	Name     string
	Patterns []string // patrones de la zona; de la aprobación o, si no, de la política vigente
	Matched  []string // rutas del cambio que la dispararon (de la aprobación)
	More     int      // rutas que no caben en Matched
	Checked  bool     // el servidor corrió la comprobación de la zona al unir
	CheckMs  int64
}

// ChangeApproval es la aprobación por la que entró un cambio.
type ChangeApproval struct {
	ID     string
	By     string
	At     time.Time
	Reason string
	Why    []string // motivos que no son una zona: comando sensible, configuración
}

// zoneRows junta las zonas de la ficha de un cambio. pol (puede ser nil) pone los patrones a las zonas que solo traen
// nombre. Sin zonas ni aprobación devuelve nil, nil.
func zoneRows(show jigd.Show, pol *jigd.ApprovalPolicy) ([]ZoneRow, *ChangeApproval) {
	var rows []ZoneRow
	idx := map[string]int{}
	row := func(name string) *ZoneRow {
		if i, ok := idx[name]; ok {
			return &rows[i]
		}
		idx[name] = len(rows)
		rows = append(rows, ZoneRow{Name: name})
		return &rows[len(rows)-1]
	}
	var appr *ChangeApproval
	var a jigd.Approval
	if raw := show.ServerSaw.Approval; len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &a) == nil && a.ID != "" {
		appr = &ChangeApproval{ID: a.ID, Why: a.Why()}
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
			appr.By, appr.Reason = firstNonEmpty(d.Human, d.By), d.Reason
			if d.Time > 0 {
				appr.At = time.UnixMilli(d.Time)
			}
		}
	}
	var by string
	if raw := show.ServerSaw.ApprovedBy; len(raw) > 0 && json.Unmarshal(raw, &by) == nil && by != "" {
		if appr == nil {
			appr = &ChangeApproval{}
		}
		appr.By = firstNonEmpty(by, appr.By)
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

// ZoneNote es la nota de la vista de archivo: la ruta está en una zona protegida.
type ZoneNote struct {
	Zones []string // nombres, en el orden de la política
	Rules []string // patrones que coincidieron con la ruta
}

// Name une los nombres de las zonas para la frase de la nota.
func (n ZoneNote) Name() string { return strings.Join(n.Zones, ", ") }

// zoneNote pregunta a jigd (zone_for) si un cambio que toque la ruta esperaría a una persona. Con la política apagada,
// o si jigd no responde, no hay nota: es una ayuda, nunca frena la vista del archivo.
func (s *Server) zoneNote(ctx context.Context, p store.Project, rel string) *ZoneNote {
	if jigd.TrunkOf(ctx) != "" { // la política de zonas que se enseña es la de principal
		return nil
	}
	zf, err := memo(s.cache, "zone_for:"+jigKey(p)+":"+rel, 10*time.Second, func() (jigd.ZoneFor, error) {
		return s.jd.ZoneFor(ctx, p.JigdProject, rel)
	})
	if err != nil || !zf.Held || len(zf.Zones) == 0 {
		return nil
	}
	n := &ZoneNote{}
	for _, z := range zf.Zones {
		n.Zones = append(n.Zones, z.Zone)
		n.Rules = appendNew(n.Rules, z.Rule...)
	}
	return n
}
