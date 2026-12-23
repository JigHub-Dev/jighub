// Package informeuso es el informe de uso de la instalación: cuántas personas la usan y cuántas no, y cuántos proyectos y
// cuánto espacio tiene cada organización, en JSON o en CSV. Lo usan «jighub admin uso», la API, MCP y jh. No lleva correos ni
// nombres de persona: solo nombres de cuenta.
package informeuso

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/cuentas"
	"jighub/internal/rls"
)

// DefaultDays son los días sin actividad a partir de los que una persona cuenta como inactiva si no se dice otra cosa.
const DefaultDays = 90

// Los estados de una persona en el informe.
const (
	Activa      = "active"
	Inactiva    = "inactive"
	Desactivada = "disabled"
)

// Las partes del informe que salen en CSV.
const (
	SeccionOrgs    = "organizations"
	SeccionCuentas = "accounts"
)

// Informe es el informe entero.
type Informe struct {
	Generated     time.Time      `json:"generated_at"`
	InactiveDays  int            `json:"inactive_days"`
	People        Personas       `json:"people"`
	Agents        Agentes        `json:"agents"`
	Organizations []Organizacion `json:"organizations"`
	Accounts      []Cuenta       `json:"accounts"`
}

// Personas resume las cuentas de persona. NeverSeen son las activas o inactivas de las que no se vio nunca nada.
type Personas struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Inactive  int `json:"inactive"`
	Disabled  int `json:"disabled"`
	NeverSeen int `json:"never_seen"`
}

// Agentes resume las cuentas de agente.
type Agentes struct {
	Total    int `json:"total"`
	Disabled int `json:"disabled"`
}

// Organizacion es lo que tiene una organización. Los tamaños son lo que jighub puede atribuir a sus proyectos.
type Organizacion struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Members  int64  `json:"members"`
	Projects int64  `json:"projects"`
	Archived int64  `json:"archived_projects"`
	Code     int64  `json:"code_bytes"`    // código e historia en jig, según la última medida
	Releases int64  `json:"release_bytes"` // adjuntos y descargables de versiones
	Packages int64  `json:"package_bytes"` // archivos de paquetes
	Other    int64  `json:"other_bytes"`   // texto, propuestas, portadas, imágenes de wiki, comprobaciones y tareas
	Total    int64  `json:"total_bytes"`
}

// Cuenta es una persona en el informe.
type Cuenta struct {
	Handle     string     `json:"handle"`
	State      string     `json:"state"` // active, inactive o disabled
	Admin      bool       `json:"admin"`
	CreatedAt  time.Time  `json:"created_at"`
	LastActive *time.Time `json:"last_active,omitempty"`
}

// ErrDays: los días no valen.
var ErrDays = errors.New("los días sin actividad son un número de 1 a 36500")

// Resumir clasifica las personas con esos días de margen.
func Resumir(people []cuentas.Persona, ahora time.Time, days int) (Personas, []Cuenta) {
	var sum Personas
	out := make([]Cuenta, 0, len(people))
	for _, p := range people {
		c := Cuenta{Handle: p.Usuario, State: Activa, Admin: p.Administra, CreatedAt: p.Alta.UTC(), LastActive: p.Actividad}
		sum.Total++
		switch {
		case p.Desactivada:
			c.State = Desactivada
			sum.Disabled++
		case p.Quieta(ahora, days):
			c.State = Inactiva
			sum.Inactive++
		default:
			sum.Active++
		}
		if !p.Desactivada && p.Actividad == nil {
			sum.NeverSeen++
		}
		out = append(out, c)
	}
	return sum, out
}

const porOrganizacion = `SELECT o.slug, o.name,
	(SELECT count(*) FROM org_members m WHERE m.org_id = o.id),
	count(p.id), count(p.id) FILTER (WHERE p.archived_at IS NOT NULL),
	COALESCE(sum(s.bytes), 0)::bigint, COALESCE(sum(x.releases), 0)::bigint, COALESCE(sum(x.packages), 0)::bigint, COALESCE(sum(x.other), 0)::bigint
FROM organizations o
LEFT JOIN projects p ON p.org_id = o.id
LEFT JOIN project_storage s ON s.project_id = p.id
LEFT JOIN LATERAL (SELECT
	(COALESCE((SELECT sum(a.size) FROM release_attachments a JOIN releases r ON r.id = a.release_id WHERE r.project_id = p.id), 0)
	 + COALESCE((SELECT sum(g.size) FROM release_assets g JOIN releases r ON r.id = g.release_id WHERE r.project_id = p.id AND g.state = 'ready'), 0)) AS releases,
	COALESCE((SELECT sum(f.size) FROM package_files f JOIN package_versions v ON v.id = f.version_id JOIN packages k ON k.id = v.package_id WHERE k.project_id = p.id), 0) AS packages,
	(COALESCE((SELECT sum(t.bytes) FROM project_text t WHERE t.project_id = p.id), 0)
	 + COALESCE((SELECT sum(octet_length(c.data)) FROM project_covers c WHERE c.project_id = p.id), 0)
	 + COALESCE((SELECT sum(octet_length(w.data)) FROM wiki_images w WHERE w.project_id = p.id), 0)
	 + COALESCE((SELECT sum(h.bytes) FROM change_checks h WHERE h.project_id = p.id), 0)
	 + COALESCE((SELECT sum(COALESCE(octet_length(pc.new_content), 0) + octet_length(pc.diff)) FROM proposals pr
	     JOIN proposal_revisions pv ON pv.proposal_id = pr.id JOIN proposal_changes pc ON pc.revision_id = pv.id AND NOT pc.reused WHERE pr.project_id = p.id), 0)
	 + COALESCE((SELECT sum(tf.size) FROM task_run_files tf JOIN task_runs tr ON tr.id = tf.run_id WHERE tr.project_id = p.id), 0)
	 + COALESCE((SELECT sum(octet_length(tl.data)) FROM task_run_log tl JOIN task_runs tr ON tr.id = tl.run_id WHERE tr.project_id = p.id), 0)
	 + COALESCE((SELECT sum(octet_length(tr.output)) FROM task_runs tr WHERE tr.project_id = p.id), 0)) AS other
	) x ON p.id IS NOT NULL
GROUP BY o.id, o.slug, o.name
ORDER BY o.slug`

// Leer arma el informe.
func Leer(ctx context.Context, pool *pgxpool.Pool, days int, ahora time.Time) (Informe, error) {
	if days <= 0 || days > cuentas.MaxDias {
		return Informe{}, ErrDays
	}
	out := Informe{Generated: ahora.UTC(), InactiveDays: days, Organizations: []Organizacion{}}
	people, err := cuentas.Personas(ctx, pool)
	if err != nil {
		return Informe{}, err
	}
	out.People, out.Accounts = Resumir(people, ahora, days)
	ctx = rls.Maintenance(ctx, "informe de uso de la instalación")
	if err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE disabled_at IS NOT NULL) FROM users
		WHERE kind = 'agent' AND deleted_at IS NULL`).Scan(&out.Agents.Total, &out.Agents.Disabled); err != nil {
		return Informe{}, err
	}
	if out.Organizations, err = organizaciones(ctx, pool); err != nil {
		return Informe{}, err
	}
	return out, nil
}

// organizaciones son las cifras de cada organización. ctx va en mantenimiento.
func organizaciones(ctx context.Context, pool *pgxpool.Pool) ([]Organizacion, error) {
	rows, err := pool.Query(ctx, porOrganizacion)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Organizacion, error) {
		var o Organizacion
		err := row.Scan(&o.Slug, &o.Name, &o.Members, &o.Projects, &o.Archived, &o.Code, &o.Releases, &o.Packages, &o.Other)
		o.Total = o.Code + o.Releases + o.Packages + o.Other
		return o, err
	})
}

// WriteCSV escribe una de las dos tablas del informe.
func (inf Informe) WriteCSV(w io.Writer, section string) error {
	cw := csv.NewWriter(w)
	switch section {
	case SeccionOrgs:
		_ = cw.Write([]string{"organization", "name", "members", "projects", "archived_projects", "code_bytes", "release_bytes", "package_bytes", "other_bytes", "total_bytes"})
		n := func(v int64) string { return strconv.FormatInt(v, 10) }
		for _, o := range inf.Organizations {
			_ = cw.Write([]string{celda(o.Slug), celda(o.Name), n(o.Members), n(o.Projects), n(o.Archived), n(o.Code), n(o.Releases), n(o.Packages), n(o.Other), n(o.Total)})
		}
	case SeccionCuentas:
		_ = cw.Write([]string{"account", "state", "admin", "created_at", "last_active"})
		for _, c := range inf.Accounts {
			last := ""
			if c.LastActive != nil {
				last = c.LastActive.UTC().Format(time.RFC3339)
			}
			_ = cw.Write([]string{celda(c.Handle), c.State, strconv.FormatBool(c.Admin), c.CreatedAt.UTC().Format(time.RFC3339), last})
		}
	default:
		return errors.New("la parte es organizations o accounts")
	}
	cw.Flush()
	return cw.Error()
}

// celda deja un texto de quien usa la instalación sin saltos ni controles y sin que una hoja de cálculo lo tome por fórmula.
func celda(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\r' || r == '\n' || r == 0x2028 || r == 0x2029:
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s))
	if s != "" && strings.ContainsRune("=+-@", rune(s[0])) {
		return "'" + s
	}
	return s
}
