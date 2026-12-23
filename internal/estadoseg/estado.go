// Package estadoseg arma el estado de seguridad de proyectos (docs/diseno/ESTADO-DE-SEGURIDAD.md): avisos de dependencias,
// hallazgos de seguridad abiertos, claves abiertas y retenidas, y la política SECURITY.md.
//
// No decide permisos: quien llama elige los proyectos (los que la persona puede leer) y marca en cuáles puede ver el detalle
// (los que puede entrar cambios, el mismo permiso que ya piden los avisos, el análisis y las claves). De un proyecto sin
// detalle no se consulta nada más que la política, que es un archivo del código.
package estadoseg

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/analysis"
	"jighub/internal/community"
	"jighub/internal/deps"
	"jighub/internal/store"
)

// SecurityCounts son los abiertos por gravedad.
type SecurityCounts struct {
	Total    int `json:"total"`
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Unknown  int `json:"unknown"` // sin gravedad
}

func (c *SecurityCounts) add(severity string, n int) {
	c.Total += n
	switch severity {
	case "critical":
		c.Critical += n
	case "high":
		c.High += n
	case "medium":
		c.Medium += n
	case "low":
		c.Low += n
	default:
		c.Unknown += n
	}
}

// SecuritySecrets son las claves sin marcar: las que entraron y las de cambios que el proyecto retuvo.
type SecuritySecrets struct {
	Open int `json:"open"`
	Held int `json:"held"`
	// Detecting: el proyecto tiene la búsqueda encendida. Apagada, las cifras son de lo que se encontró antes.
	Detecting bool `json:"detecting"`
}

// SecurityPolicyFile dice si hay política de seguridad y de dónde sale.
type SecurityPolicyFile struct {
	Present bool   `json:"present"`
	Path    string `json:"path,omitempty"`
	From    string `json:"from,omitempty"` // organización/perfil si es heredada
}

// ProjectSecurity es el estado de un proyecto para quien lo pidió. Lo que no puede ver, o no se sabe en esta instalación,
// va en null: nunca en cero.
type ProjectSecurity struct {
	Project string `json:"project"` // organización/proyecto
	// Detail: quien lo pide puede entrar cambios. Sin eso solo sale la política.
	Detail       bool            `json:"detail"`
	Dependencies *SecurityCounts `json:"dependency_alerts"`
	Findings     *SecurityCounts `json:"security_findings"`
	// Checked: ya se leyeron las dependencias. Sin eso, cero avisos no quiere decir nada.
	Checked *bool `json:"dependencies_checked"`
	// Analyzed: hay algún SARIF vigente. Sin él, cero hallazgos no quiere decir nada.
	Analyzed *bool               `json:"security_analyzed"`
	Secrets  *SecuritySecrets    `json:"secrets"`
	Policy   *SecurityPolicyFile `json:"policy"`
}

// Target es un proyecto que quien mira puede leer.
type Target struct {
	ID   uuid.UUID
	Name string // organización/proyecto
	// Detail: puede entrar cambios en él.
	Detail bool
}

// Profile es el proyecto `perfil` de la organización, cuando quien mira lo puede leer.
type Profile struct {
	ID   uuid.UUID
	Name string // organización/perfil
}

// Reader junta de dónde sale cada cosa. Un servicio nil deja su parte en null.
type Reader struct {
	Q         store.Querier
	Secrets   bool // hay búsqueda de claves
	Deps      *deps.Service
	Analysis  *analysis.Service
	Community *community.Service
}

// Read devuelve un estado por proyecto, en el mismo orden. ctx lleva la organización de todos ellos.
func (r Reader) Read(ctx context.Context, targets []Target, profile *Profile) ([]ProjectSecurity, error) {
	out := make([]ProjectSecurity, len(targets))
	var all, detail []uuid.UUID
	for _, t := range targets {
		all = append(all, t.ID)
		if t.Detail {
			detail = append(detail, t.ID)
		}
	}
	if profile != nil {
		all = append(all, profile.ID)
	}

	alerts := map[uuid.UUID]deps.OrgCount{}
	var computed map[uuid.UUID]bool
	if r.Deps != nil {
		counts, err := r.Deps.OrgCounts(ctx, detail)
		if err != nil {
			return nil, err
		}
		for _, c := range counts {
			alerts[c.Project] = c
		}
		if computed, err = r.Deps.Computed(ctx, detail); err != nil {
			return nil, err
		}
	}
	var findings map[uuid.UUID]map[string]int
	if r.Analysis != nil {
		var err error
		if findings, err = r.Analysis.OpenSecurity(ctx, detail); err != nil {
			return nil, err
		}
	}
	var policies map[uuid.UUID]string
	if r.Community != nil && len(all) > 0 {
		var err error
		if policies, err = r.Community.SecurityPolicies(ctx, all); err != nil {
			return nil, err
		}
	}

	for i, t := range targets {
		p := ProjectSecurity{Project: t.Name, Detail: t.Detail}
		if r.Community != nil {
			p.Policy = &SecurityPolicyFile{}
			if path := policies[t.ID]; path != "" {
				p.Policy.Present, p.Policy.Path = true, path
			} else if profile != nil && profile.ID != t.ID && policies[profile.ID] != "" {
				p.Policy.Present, p.Policy.Path, p.Policy.From = true, policies[profile.ID], profile.Name
			}
		}
		if t.Detail {
			if r.Deps != nil {
				c := alerts[t.ID]
				checked := computed[t.ID]
				p.Checked = &checked
				p.Dependencies = &SecurityCounts{Total: c.Total(), Critical: c.Critical, High: c.High, Medium: c.Medium, Low: c.Low, Unknown: c.Unknown}
			}
			if r.Analysis != nil {
				by, analyzed := findings[t.ID]
				p.Findings, p.Analyzed = &SecurityCounts{}, &analyzed
				for severity, n := range by {
					p.Findings.add(severity, n)
				}
			}
			if r.Secrets {
				n, err := r.Q.CountLeakedSecrets(ctx, t.ID)
				if err != nil {
					return nil, err
				}
				settings, err := r.Q.GetSecretSettings(ctx, t.ID)
				if errors.Is(err, pgx.ErrNoRows) {
					settings.Detect = true // sin ajustes guardados, encendida
				} else if err != nil {
					return nil, err
				}
				p.Secrets = &SecuritySecrets{Open: int(n.OpenCount), Held: int(n.HeldCount), Detecting: settings.Detect}
			}
		}
		out[i] = p
	}
	return out, nil
}

// Grave son los críticos y altos de dependencias y análisis, más las claves abiertas: lo que se mira primero.
func (p ProjectSecurity) Grave() int {
	n := 0
	if p.Dependencies != nil {
		n += p.Dependencies.Critical + p.Dependencies.High
	}
	if p.Findings != nil {
		n += p.Findings.Critical + p.Findings.High
	}
	if p.Secrets != nil {
		n += p.Secrets.Open
	}
	return n
}
