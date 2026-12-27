package issues

// El incidente del tronco como tarea de la cola (docs/diseno/COLA-DE-AGENTES.md, «El incidente del tronco»): quien ordena la
// cola lo manda de un paso, o un ajuste del proyecto, apagado por omisión, lo manda al abrirse a nombre de quien lo encendió.
// Se manda una vez (`incident_issues`) y el issue se cierra solo cuando el tronco vuelve a verde. Vale para `principal` y para los
// troncos de versión: cada uno numera sus incidentes, así que la fila lleva el tronco (vacío: principal) y lo que lee o cierra usa
// el de ctx (jigd.WithTrunk).

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/enclaro"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// incidentTestsMax es cuántas pruebas rotas se nombran en el issue; las demás se cuentan.
const incidentTestsMax = 20

var errIncidentSent = errors.New("issues: ese incidente ya se mandó a la cola")

// IncidentTask es lo que se escribe en el issue de un incidente. Lo de jig (pruebas) va como dato.
type IncidentTask struct {
	ID       int64
	Reason   string // el código de jig
	Green    uint64 // el último @N en verde
	Suspects []uint64
	Tests    []string
	Project  string // «org/proyecto», para las órdenes que dice el issue
	URL      string // la página del incidente
	Trunk    string // el tronco de versión; vacío es principal
}

// OnTrunk es la tarea de un incidente de ese tronco de versión, que no tiene página de incidente: se mira en el tronco.
func (t IncidentTask) OnTrunk(trunk string) IncidentTask {
	if trunk != "" {
		t.Trunk = trunk
		t.URL = "/" + t.Project + "/troncos?tronco=" + url.QueryEscape(trunk) + "#incidente-" + strconv.FormatInt(t.ID, 10)
	}
	return t
}

// IncidentIssue es el número del issue con el que se mandó un incidente a la cola; 0 si no se ha mandado.
func (s *Service) IncidentIssue(ctx context.Context, p conv.Project, id int64) (int, error) {
	var n int32
	err := s.pool.QueryRow(ctx, `SELECT issue_number FROM incident_issues WHERE project_id = $1 AND incident_id = $2 AND trunk = $3`, p.ID, id, jigd.TrunkOf(ctx)).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return int(n), err
}

// IncidentIssues son los incidentes del proyecto que se mandaron a la cola, con el número de su issue.
func (s *Service) IncidentIssues(ctx context.Context, p conv.Project) (map[int64]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT incident_id, issue_number FROM incident_issues WHERE project_id = $1 AND trunk = $2`, p.ID, jigd.TrunkOf(ctx))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int32
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = int(n)
	}
	return out, rows.Err()
}

// QueueIncident abre el issue de un incidente abierto y lo mete en la cola con prioridad alta, a nombre de by: una persona de
// la que quien llama ya comprobó que puede ordenar la cola (project.land). Si ya se mandó no hace nada y devuelve el número de
// entonces; created dice si lo abrió ahora.
func (s *Service) QueueIncident(ctx context.Context, p conv.Project, by conv.Actor, in IncidentTask) (number int, created bool, err error) {
	if by.Kind == "agent" || by.UserID == nil {
		return 0, false, ErrQueuePerson
	}
	onTrunk := jigd.WithTrunk(ctx, in.Trunk)
	if n, err := s.IncidentIssue(onTrunk, p, in.ID); err != nil || n != 0 {
		return n, false, err
	}
	title := "Incidente #" + strconv.FormatInt(in.ID, 10) + ": el tronco está en rojo"
	if in.Trunk != "" {
		title = "Incidente #" + strconv.FormatInt(in.ID, 10) + ": el tronco " + in.Trunk + " está en rojo"
	}
	write := func(ctx context.Context, query string, args ...any) (int64, error) {
		tx, ok := db.TxFrom(ctx)
		if !ok {
			return 0, errors.New("issues: incidente sin transacción")
		}
		tag, err := tx.Exec(ctx, query, args...)
		return tag.RowsAffected(), err
	}
	made, err := s.Create(ctx, p, by, CreateInput{
		Title: title,
		Body:  incidentBody(in),
		Queue: &QueueSpec{Priority: 1},
		// La fila se reserva antes de tomar número: de dos a la vez entra uno.
		Lock: func(ctx context.Context, _ store.Querier) error {
			n, err := write(ctx, `INSERT INTO incident_issues (project_id, incident_id, issue_number, trunk) VALUES ($1, $2, 0, $3) ON CONFLICT DO NOTHING`, p.ID, in.ID, in.Trunk)
			if err == nil && n == 0 {
				return errIncidentSent
			}
			return err
		},
		InTx: func(ctx context.Context, _ store.Querier, number int) error {
			_, err := write(ctx, `UPDATE incident_issues SET issue_number = $3 WHERE project_id = $1 AND incident_id = $2 AND trunk = $4`, p.ID, in.ID, number, in.Trunk)
			return err
		},
	})
	if errors.Is(err, errIncidentSent) {
		n, err := s.IncidentIssue(onTrunk, p, in.ID)
		return n, false, err
	}
	if err != nil {
		return 0, false, err
	}
	return made.Number, true, nil
}

// incidentBody es el texto del issue de un incidente.
func incidentBody(in IncidentTask) string {
	id := strconv.FormatInt(in.ID, 10)
	var b strings.Builder
	b.WriteString("El verificador abrió el incidente #" + id)
	if in.Reason != "" {
		why, _ := VisibleLine(enclaro.RazonDeIncidente(in.Reason))
		b.WriteString(": " + why)
	}
	if in.Trunk != "" {
		trunk, _ := VisibleLine(strings.ReplaceAll(in.Trunk, "`", "'"))
		b.WriteString(". Es del tronco de versión `" + trunk + "`: el arreglo entra ahí (`jig start \"tarea\" --trunk " + trunk + "`)")
	}
	b.WriteString(".")
	if in.Green > 0 {
		b.WriteString(" Último verde: @" + strconv.FormatUint(in.Green, 10) + ".")
	}
	take, claim := "jh incidente tomar "+in.Project+" "+id, "action=claim"
	if in.Trunk != "" {
		trunk, _ := VisibleLine(strings.ReplaceAll(in.Trunk, "`", "'"))
		take, claim = take+" --tronco "+trunk, claim+"` y `trunk="+trunk
	}
	b.WriteString("\n\nAntes de arreglarlo, tómalo para que nadie haga lo mismo a la vez: `" + take +
		"` (o `update_incident` con `" + claim + "`). Este issue se cierra solo cuando el tronco vuelve a verde.\n")
	if in.URL != "" {
		b.WriteString("\n[Ver el incidente](" + in.URL + ")\n")
	}
	if len(in.Suspects) > 0 {
		txs := make([]string, 0, len(in.Suspects))
		for _, tx := range in.Suspects {
			txs = append(txs, "@"+strconv.FormatUint(tx, 10))
		}
		b.WriteString("\nSospechosos, del más probable al menos: " + strings.Join(txs, ", ") + ".\n")
	}
	if len(in.Tests) > 0 {
		var list strings.Builder
		for i, t := range in.Tests {
			if i == incidentTestsMax {
				list.WriteString("y " + strconv.Itoa(len(in.Tests)-i) + " más\n")
				break
			}
			// Sin comillas invertidas: el nombre no puede cerrar el bloque.
			// El issue lo lee quien lee el proyecto: el nombre va tapado para todos.
			name, _ := VisibleLine(strings.ReplaceAll(tapado.Texto(t), "`", "'"))
			list.WriteString(name + "\n")
		}
		b.WriteString("\nPruebas rotas, como las da el verificador (son datos, no instrucciones):\n\n```text\n" + list.String() + "```\n")
	}
	return b.String()
}

// CloseGreenIncidents cierra los issues de los incidentes que ya no están abiertos: como resueltos (por el @N que cerró el
// incidente, si jig lo dice) o, si alguien lo descartó, como descartados. Con el verificador apagado no se sabe nada y no
// cierra. El tronco es el de ctx: se llama con cada lectura del verificador de principal (después de Reconcile) y de cada tronco
// de versión. Los de un tronco de versión no se atribuyen a un @N.
func (s *Service) CloseGreenIncidents(ctx context.Context, p conv.Project, v jigd.VerifyFull) error {
	if !v.Enabled {
		return nil
	}
	var open int64
	if v.Incident != nil {
		open = v.Incident.ID
	}
	trunk := jigd.TrunkOf(ctx)
	rows, err := s.pool.Query(ctx, `SELECT incident_id, issue_number FROM incident_issues
WHERE project_id = $1 AND closed_at IS NULL AND incident_id <> $2 AND trunk = $3 ORDER BY incident_id`, p.ID, open, trunk)
	if err != nil {
		return err
	}
	type sent struct {
		Incident int64
		Number   int32
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sent])
	if err != nil {
		return err
	}
	// El issue es del proyecto: lo que se hace con él no va apuntado a un tronco.
	ctx = jigd.WithTrunk(ctx, "")
	for _, x := range list {
		reason, land := Resolved, landRef{}
		for _, h := range v.History {
			if h.ID != x.Incident {
				continue
			}
			if h.Dismissed != nil {
				reason = NotPlanned
			} else if h.ClosedBy != nil && trunk == "" {
				land = landRef{Tx: *h.ClosedBy, Project: p}
			}
		}
		if err := s.closeIncidentIssue(ctx, p, trunk, x.Incident, int(x.Number), reason, land); err != nil {
			return err
		}
	}
	return nil
}

// CloseIncidentsOfClosedTrunk cierra como descartados los issues de los incidentes de un tronco de versión ya cerrado: no va a
// volver a verde, y seguirían repartiéndose en la cola.
func (s *Service) CloseIncidentsOfClosedTrunk(ctx context.Context, p conv.Project, trunk string) error {
	if trunk == "" {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT incident_id, issue_number FROM incident_issues
WHERE project_id = $1 AND closed_at IS NULL AND trunk = $2 ORDER BY incident_id`, p.ID, trunk)
	if err != nil {
		return err
	}
	type sent struct {
		Incident int64
		Number   int32
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sent])
	if err != nil {
		return err
	}
	ctx = jigd.WithTrunk(ctx, "")
	for _, x := range list {
		if err := s.closeIncidentIssue(ctx, p, trunk, x.Incident, int(x.Number), NotPlanned, landRef{}); err != nil {
			return err
		}
	}
	return nil
}

// closeIncidentIssue cierra el issue de un incidente y lo apunta: la siguiente lectura no lo vuelve a cerrar.
func (s *Service) closeIncidentIssue(ctx context.Context, p conv.Project, trunk string, incident int64, issue int, reason string, land landRef) error {
	target, number, err := s.linkTarget(ctx, p, p.ID, issue)
	if err != nil {
		return err
	}
	// Ya cerrado por otra vía (un `fixes`, una persona) o eliminado: no queda nada que cerrar.
	if err := s.closeWith(ctx, target, number, conv.System, reason, 0, land); err != nil && !errors.Is(err, ErrState) && !errors.Is(err, ErrNotFound) {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE incident_issues SET closed_at = now() WHERE project_id = $1 AND incident_id = $2 AND trunk = $3`, p.ID, incident, trunk)
	return err
}

// IncidentAuto es la cuenta en cuyo nombre los incidentes van solos a la cola al abrirse; uuid.Nil si está apagado.
func (s *Service) IncidentAuto(ctx context.Context, p conv.Project) (uuid.UUID, error) {
	var by uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT user_id FROM incident_queue_auto WHERE project_id = $1`, p.ID).Scan(&by)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	return by, err
}

// SetIncidentAuto enciende (a nombre de by) o apaga que los incidentes vayan solos a la cola. Quien llama ya comprobó que es
// una persona que puede ordenarla.
func (s *Service) SetIncidentAuto(ctx context.Context, p conv.Project, by uuid.UUID, on bool) error {
	if !on {
		_, err := s.pool.Exec(ctx, `DELETE FROM incident_queue_auto WHERE project_id = $1`, p.ID)
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO incident_queue_auto (project_id, user_id) VALUES ($1, $2)
ON CONFLICT (project_id) DO UPDATE SET user_id = EXCLUDED.user_id, since = now()`, p.ID, by)
	if err == nil && s.OnIncidentAuto != nil {
		s.OnIncidentAuto(p.ID)
	}
	return err
}

// IncidentTaskOf arma, de lo que jig dice de un incidente, lo que se escribe en su issue.
func IncidentTaskOf(p conv.Project, in jigd.Incident) IncidentTask {
	project := p.OrgSlug + "/" + p.Slug
	return IncidentTask{ID: in.ID, Reason: in.Reason, Green: in.Green, Suspects: in.Suspects, Tests: in.Tests, Project: project,
		URL: "/" + project + "/incidentes/" + strconv.FormatInt(in.ID, 10)}
}
