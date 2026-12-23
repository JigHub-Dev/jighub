package mcpsrv

// Entornos y despliegues desde MCP: verlos, qué sale en una subida, apuntar un despliegue y su resultado, y pedir la vuelta
// atrás. El visto bueno y configurar entornos son de personas y no tienen herramienta. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type environmentsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	cursorInput
	textInput
}

type pendingDeployInput struct {
	Project     string  `json:"project" jsonschema:"org/proyecto"`
	Environment string  `json:"environment" jsonschema:"nombre del entorno, por ejemplo produccion"`
	From        *uint64 `json:"from,omitempty" jsonschema:"@N de partida; sin él, lo que tiene el entorno (0 es el principio)"`
	To          *uint64 `json:"to,omitempty" jsonschema:"@N de llegada; sin él, la punta del tronco"`
	Deployment  string  `json:"deployment,omitempty" jsonschema:"identificador de un despliegue del entorno: cuenta lo que subió con él (o traería, si no ha terminado), en vez de from y to"`
	textInput
}

type deploymentsInput struct {
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Environment string `json:"environment,omitempty" jsonschema:"solo los de ese entorno"`
	Cursor      string `json:"cursor,omitempty" jsonschema:"para seguir la lista"`
	textInput
}

type deploymentApprovalsInput struct {
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Environment string `json:"environment,omitempty" jsonschema:"solo las de ese entorno"`
	Cursor      string `json:"cursor,omitempty" jsonschema:"para seguir la lista"`
	textInput
}

type deploymentRefInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"identificador del despliegue"`
	textInput
}

type recordDeploymentInput struct {
	idemInput
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Environment string `json:"environment" jsonschema:"nombre del entorno"`
	Change      uint64 `json:"change,omitempty" jsonschema:"el @N del tronco principal que se despliega (o release)"`
	Release     string `json:"release,omitempty" jsonschema:"en vez de change, la etiqueta de una versión publicada o latest"`
	Note        string `json:"note,omitempty" jsonschema:"nota de 500 caracteres como mucho"`
	LogURL      string `json:"log_url,omitempty" jsonschema:"enlace http o https al registro"`
}

type deploymentStateInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"identificador del despliegue"`
	State   string `json:"state" jsonschema:"en_curso, correcto, fallido o cancelado"`
	Note    string `json:"note,omitempty" jsonschema:"qué pasó, 500 caracteres como mucho"`
	LogURL  string `json:"log_url,omitempty" jsonschema:"enlace http o https al registro"`
}

type rollbackInput struct {
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Environment string `json:"environment" jsonschema:"nombre del entorno"`
}

// rollbackAskInput es rollbackInput con la clave de «rollback_environment», que crea; las demás que lo usan no la admiten.
type rollbackAskInput struct {
	rollbackInput
	idemInput
}

type deploymentData struct {
	Retires *struct {
		CurrentTx uint64   `json:"current_tx"`
		Total     int64    `json:"total"`
		Changes   []string `json:"changes"`
	} `json:"retires"`
	ID          string    `json:"id"`
	Environment string    `json:"environment"`
	Tx          uint64    `json:"tx"`
	State       string    `json:"state"`
	Rollback    bool      `json:"rollback"`
	LogURL      string    `json:"log_url"`
	Note        string    `json:"note"`
	OutcomeNote string    `json:"outcome_note"`
	RequestedBy string    `json:"requested_by"`
	Automatic   bool      `json:"automatic"`
	NoApprover  string    `json:"no_approver"`
	DecidedBy   string    `json:"decided_by"`
	CreatedAt   time.Time `json:"created_at"`
	URL         string    `json:"url"`
	Waiting     string    `json:"waiting"`
	SkippedBy   string    `json:"skipped_by"`
	Approvals   int       `json:"approvals"`
	Required    int       `json:"approvals_required"`
	Approvers   []string  `json:"approvers"`
	ExpiresAt   time.Time `json:"expires_at"`
	Events      []struct {
		State string    `json:"state"`
		By    string    `json:"by"`
		Note  string    `json:"note"`
		At    time.Time `json:"at"`
	} `json:"events"`
}

type environmentData struct {
	Name          string            `json:"name"`
	URL           string            `json:"url"`
	Protected     bool              `json:"protected"`
	NeedsApproval bool              `json:"needs_approval"`
	NoAuthors     bool              `json:"authors_cannot_approve"`
	PeopleOnly    bool              `json:"people_only"`
	Deployers     []string          `json:"deployers"`
	VerifiedOnly  bool              `json:"verified_only"`
	WaitMinutes   int               `json:"wait_minutes"`
	PreviousMin   int               `json:"previous_minutes"`
	AutoRollback  bool              `json:"auto_rollback"`
	Window        string            `json:"window"`
	RespectFreeze bool              `json:"respects_freeze"`
	Approvals     int               `json:"approvals_required"`
	ExpireHours   int               `json:"expire_hours"`
	OneAtATime    bool              `json:"one_at_a_time"`
	NeedsPrevious bool              `json:"requires_previous"`
	ReleasedOnly  bool              `json:"released_only"`
	Approvers     []string          `json:"approvers"`
	AutoRequest   string            `json:"auto_request"`
	Locked        bool              `json:"locked"`
	LockedBy      string            `json:"locked_by"`
	LockReason    string            `json:"lock_reason"`
	Variables     map[string]string `json:"variables"`
	RunTimeout    int               `json:"run_timeout_minutes"`
	Current       *deploymentData   `json:"current"`
	BehindTip     int64             `json:"behind_tip"`
	Previous      string            `json:"previous"`
	BehindPrev    int64             `json:"behind_previous"`
	Open          []deploymentData  `json:"open"`
	LastFailed    *deploymentData   `json:"last_failed"`
	RollbackTx    uint64            `json:"rollback_tx"`
}

// retiresLines dice qué quitaría del entorno un pedido anterior a lo puesto. Los motivos son texto ajeno.
func retiresLines(t *text, d deploymentData) {
	r := d.Retires
	if r == nil {
		return
	}
	t.line("Es anterior a lo puesto, @%d: lo decide una persona. Retiraría %d cambios.", r.CurrentTx, r.Total)
	for _, c := range r.Changes {
		t.line("  %s", t.inline(c, 300))
	}
}

// decisionLines dice quién puede decidir un pedido y cuándo caduca. Los nombres son texto ajeno.
func decisionLines(t *text, d deploymentData) {
	if d.State != "pedido" {
		return
	}
	if len(d.Approvers) > 0 {
		t.line("Dan el visto bueno: %s.", t.inline(strings.Join(d.Approvers, ", "), 600))
	}
	if !d.ExpiresAt.IsZero() {
		t.line("Si nadie decide, caduca el %s UTC.", d.ExpiresAt.UTC().Format("2006-01-02 15:04"))
	}
}

// deploymentLine es un despliegue en una línea, sin las notas (van aparte, como texto ajeno).
func deploymentLine(t *text, d deploymentData) string {
	s := "@" + strconv.FormatUint(d.Tx, 10) + " en " + t.inline(d.Environment, 60) + " · " + enClaro(d.State)
	if d.Rollback {
		s += " · vuelta atrás"
	}
	s += " · " + t.inline(d.RequestedBy, 80)
	if when := day(d.CreatedAt); when != "" {
		s += " · " + when
	}
	return s + " · id " + d.ID
}

func registerDeployments(srv *mcp.Server, s *session) {
	add(srv, "deployment_approvals", "Historial de aprobaciones", "Quién dio o negó el visto bueno a cada despliegue, quién saltó una espera y qué pedidos caducaron o fueron sustituidos, lo más nuevo primero.", true, s.deploymentApprovals)
	add(srv, "list_environments", "Ver los entornos", "Los entornos de un proyecto: qué @N hay en cada uno, cuánto le falta y qué pedidos hay abiertos. Solo de proyectos a los que perteneces.", true, s.listEnvironments)
	add(srv, "list_org_environments", "Entornos de una organización", "Qué @N hay en cada entorno de los proyectos que puedes ver de una organización, con lo que espera visto bueno, lo que está en curso y los bloqueos.", true, s.listOrgEnvironments)
	add(srv, "check_deploy", "Comprobar un despliegue antes de pedirlo", "Sin apuntar nada: si el pedido de un @N en un entorno se admitiría, cuántos vistos buenos haría falta y por qué no podría empezar todavía. Úsala antes de record_deployment.", true, s.checkDeploy)
	add(srv, "pending_deploy", "Qué sale en una subida", "Los cambios entre lo que tiene un entorno y la punta del tronco (o entre from y to, o lo que subió con un despliegue), con los issues que corrigen y lo que se retira.", true, s.pendingDeploy)
	add(srv, "deployment_metrics", "Métricas de despliegue", "De un entorno en los últimos días: despliegues por semana, cuánto tarda un cambio en llegar y cuántos fallan o se deshacen.", true, s.deploymentMetrics)
	add(srv, "list_deployments", "Historial de despliegues", "Los despliegues de un proyecto o de un entorno, del más nuevo al más viejo.", true, s.listDeployments)
	add(srv, "get_deployment", "Ver un despliegue", "Un despliegue con su estado, notas y cambios de estado. Úsala para saber si ya tiene el visto bueno.", true, s.getDeployment)
	addCreate(srv, "record_deployment", "Apuntar un despliegue", "Apunta que vas a desplegar un @N: queda autorizado o, si el entorno pide visto bueno, a la espera de una persona (no despliegues hasta estar autorizado). jighub no despliega. Hazlo solo si te pidieron desplegar. Pide project.deploy.", s.recordDeployment)
	add(srv, "set_deployment_status", "Contar cómo va un despliegue", "Pasa un despliegue a en_curso, correcto, fallido o cancelado. Di correcto solo si el despliegue terminó de verdad. Pide project.deploy.", false, s.setDeploymentStatus)
	add(srv, "lock_environment", "Bloquear un entorno", "Impide que empiece ningún despliegue en un entorno, salvo la vuelta atrás: para parar mientras se mira un fallo. Di por qué. Pide project.deploy.", false, s.lockEnvironment)
	add(srv, "unlock_environment", "Desbloquear un entorno", "Quita el bloqueo que pusiste tú; el de otra persona lo quita ella en la web. Pide project.deploy.", false, s.unlockEnvironment)
	addCreate(srv, "rollback_environment", "Pedir la vuelta atrás", "Apunta un pedido del @N correcto anterior al que tiene el entorno. No cambia nada por sí solo: lo aplica quien despliega. Hazlo solo si te lo pidieron. Pide project.deploy.", func(ctx context.Context, in rollbackAskInput) (string, error) {
		return s.rollbackEnvironment(ctx, in.rollbackInput)
	})
}

// segment es un trozo de ruta que escribe quien llama.
func segment(v, what string) (string, error) {
	if v = strings.TrimSpace(v); v == "" || v == "." || v == ".." {
		return "", errors.New("falta «" + what + "»")
	}
	return url.PathEscape(v), nil
}

func (s *session) listEnvironments(ctx context.Context, in environmentsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var pg page[environmentData]
	if err := s.get(ctx, withCursor(base+"/environments", in.Cursor), &pg); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(pg.Data) == 0 {
		t.line("%s no tiene entornos. Los crea una persona en los ajustes del proyecto.", in.Project)
		return t.finish(), nil
	}
	for _, e := range pg.Data {
		var rules []string
		if e.Locked {
			rules = append(rules, "BLOQUEADO por "+t.inline(e.LockedBy, 80)+": "+t.inline(e.LockReason, 500))
		}
		for _, name := range slices.Sorted(maps.Keys(e.Variables)) {
			rules = append(rules, t.inline(name, 64)+"="+t.inline(e.Variables[name], 1000))
		}
		if e.PeopleOnly {
			rules = append(rules, "solo despliegan "+t.inline(strings.Join(e.Deployers, ", "), 600))
		}
		if e.Approvals > 1 {
			rules = append(rules, "pide "+strconv.Itoa(e.Approvals)+" vistos buenos")
		} else if e.NeedsApproval {
			rules = append(rules, "pide visto bueno")
		}
		if e.AutoRequest != "" {
			rules = append(rules, "pide solo («"+t.inline(e.AutoRequest, 20)+"»)")
		}
		if len(e.Approvers) > 0 {
			rules = append(rules, "dan el visto bueno "+t.inline(strings.Join(e.Approvers, ", "), 600))
		}
		if e.NeedsPrevious {
			rules = append(rules, "solo lo que ya está en el anterior")
		}
		if e.ReleasedOnly {
			rules = append(rules, "solo versiones publicadas")
		}
		if e.OneAtATime {
			rules = append(rules, "uno a la vez, y un pedido nuevo sustituye al que espera")
		}
		if e.RunTimeout > 0 {
			rules = append(rules, "en curso más de "+strconv.Itoa(e.RunTimeout)+" min se da por fallido: cierra el despliegue antes")
		}
		if e.ExpireHours > 0 {
			rules = append(rules, "un pedido sin decidir caduca en "+strconv.Itoa(e.ExpireHours)+" h")
		}
		if e.VerifiedOnly {
			rules = append(rules, "solo @N verificados")
		}
		if e.AutoRollback {
			rules = append(rules, "vuelve atrás solo si falla")
		}
		if e.PreviousMin > 0 {
			rules = append(rules, "antes lleva "+strconv.Itoa(e.PreviousMin)+" min en el entorno anterior")
		}
		if e.WaitMinutes > 0 {
			rules = append(rules, "espera "+strconv.Itoa(e.WaitMinutes)+" min")
		}
		if e.Window != "" {
			rules = append(rules, "empieza solo "+t.inline(e.Window, 300))
		}
		if e.RespectFreeze {
			rules = append(rules, "no empieza durante una congelación")
		}
		head := t.inline(e.Name, 60)
		if e.URL != "" {
			head += " (" + t.inline(e.URL, 200) + ")"
		}
		if len(rules) > 0 {
			head += " · " + strings.Join(rules, ", ")
		}
		t.line("%s", head)
		if e.Current == nil {
			t.line("  Nada desplegado. Cambios hasta la punta: %d.", e.BehindTip)
		} else {
			t.line("  %s", deploymentLine(t, *e.Current))
			t.line("  Faltan hasta la punta: %d.", e.BehindTip)
		}
		if e.Previous != "" {
			t.line("  Frente a %s le faltan: %d.", t.inline(e.Previous, 60), e.BehindPrev)
		}
		if e.LastFailed != nil {
			t.line("  El último intento falló: %s", deploymentLine(t, *e.LastFailed))
		}
		if e.RollbackTx > 0 {
			t.line("  rollback_environment pediría volver a @%d.", e.RollbackTx)
		}
		for _, d := range e.Open {
			t.line("  Abierto: %s", deploymentLine(t, d))
			if d.Waiting != "" {
				t.line("    %s", t.inline(d.Waiting, 600))
			}
		}
	}
	pg.more(t)
	return t.finish(), nil
}

func (s *session) pendingDeploy(ctx context.Context, in pendingDeployInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	name, err := segment(in.Environment, "environment")
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.From != nil {
		q.Set("from", strconv.FormatUint(*in.From, 10))
	}
	if in.To != nil {
		q.Set("to", strconv.FormatUint(*in.To, 10))
	}
	if in.Deployment != "" {
		q.Set("deployment", in.Deployment)
	}
	path := base + "/environments/" + name + "/pending"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var v struct {
		FromTx uint64 `json:"from_tx"`
		ToTx   uint64 `json:"to_tx"`
		Text   string `json:"text"`
	}
	if err := s.get(ctx, path, &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("%s, de @%d a @%d:", t.inline(in.Environment, 60), v.FromTx, v.ToTx)
	t.open()
	t.code(v.Text, 20000)
	t.close()
	return t.finish(), nil
}

func (s *session) listDeployments(ctx context.Context, in deploymentsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Environment != "" {
		q.Set("environment", in.Environment)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	path := base + "/deployments"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var pg page[deploymentData]
	if err := s.get(ctx, path, &pg); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(pg.Data) == 0 {
		t.line("No hay despliegues.")
	}
	for _, d := range pg.Data {
		t.line("%s", deploymentLine(t, d))
	}
	if pg.Next != "" {
		t.line("Hay más: cursor=%s", pg.Next)
	}
	return t.finish(), nil
}

func (s *session) deploymentApprovals(ctx context.Context, in deploymentApprovalsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Environment != "" {
		q.Set("environment", in.Environment)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	path := base + "/deployments/approvals"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var pg page[struct {
		Deployment  string    `json:"deployment"`
		Environment string    `json:"environment"`
		Tx          uint64    `json:"tx"`
		Decision    string    `json:"decision"`
		By          string    `json:"by"`
		Note        string    `json:"note"`
		At          time.Time `json:"at"`
		RequestedBy string    `json:"requested_by"`
	}]
	if err := s.get(ctx, path, &pg); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(pg.Data) == 0 {
		t.line("No hay ninguna decisión apuntada.")
		return t.finish(), nil
	}
	t.open() // las notas y los nombres son texto ajeno
	for _, d := range pg.Data {
		t.line("%s · %s · %s · @%d en %s · pedido por %s · id %s %s", day(d.At), t.inline(enClaro(d.Decision), 20), t.inline(d.By, 80), d.Tx, t.inline(d.Environment, 60),
			t.inline(d.RequestedBy, 80), t.inline(d.Deployment, 40), t.inline(d.Note, 500))
	}
	t.close()
	if pg.Next != "" {
		t.line("Hay más: cursor=%s", pg.Next)
	}
	return t.finish(), nil
}

func (s *session) getDeployment(ctx context.Context, in deploymentRefInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id, err := segment(in.ID, "id")
	if err != nil {
		return "", err
	}
	var d deploymentData
	if err := s.get(ctx, base+"/deployments/"+id, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("%s", deploymentLine(t, d))
	if d.DecidedBy != "" {
		t.line("Visto bueno o rechazo de %s.", t.inline(d.DecidedBy, 80))
	}
	if d.State == "pedido" && d.Required > 1 {
		t.line("Vistos buenos: %d de %d.", d.Approvals, d.Required)
	}
	if d.SkippedBy != "" {
		t.line("%s saltó la espera.", t.inline(d.SkippedBy, 80))
	}
	t.open()
	if d.Waiting != "" { // lleva el motivo de la congelación, que es texto ajeno
		t.line("%s", t.inline(d.Waiting, 600))
	}
	retiresLines(t, d)
	decisionLines(t, d)
	if d.Automatic && d.State == "pedido" {
		t.line("Lo pidió jighub solo: no puede aprobarlo quien escribió lo que entra ni quien responde del agente que lo escribió.")
	}
	if d.NoApprover != "" {
		t.line("%s", t.inline(d.NoApprover, 600))
	}
	if d.LogURL != "" {
		t.line("Registro: %s", t.inline(d.LogURL, 500))
	}
	if d.Note != "" {
		t.line("Nota: %s", t.inline(d.Note, 500))
	}
	if d.OutcomeNote != "" {
		t.line("Resultado: %s", t.inline(d.OutcomeNote, 500))
	}
	for _, e := range d.Events {
		t.line("  %s · %s · %s %s", day(e.At), enClaro(e.State), t.inline(e.By, 80), t.inline(e.Note, 500))
	}
	t.close()
	t.line("%s", d.URL)
	return t.finish(), nil
}

// wrote es lo que se contesta tras apuntar o mover un despliegue.
func (s *session) wrote(ctx context.Context, d deploymentData, said string) string {
	t := newText(ctx, textInput{})
	t.line("%s: %s", said, deploymentLine(t, d))
	if d.State == "pedido" {
		t.line("Espera el visto bueno de una persona, que se da en la web. No despliegues todavía: míralo con get_deployment.")
	}
	if d.Retires != nil || len(d.Approvers) > 0 || !d.ExpiresAt.IsZero() {
		t.open()
		retiresLines(t, d)
		decisionLines(t, d)
		t.close()
	}
	if d.Waiting != "" {
		t.line("No lo apliques todavía.")
		t.open()
		t.line("%s", t.inline(d.Waiting, 600))
		t.close()
	}
	t.line("%s", d.URL)
	return t.finish()
}

func (s *session) recordDeployment(ctx context.Context, in recordDeploymentInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body := map[string]any{"environment": in.Environment, "note": in.Note, "log_url": in.LogURL}
	if in.Change > 0 {
		body["tx"] = in.Change
	}
	if in.Release != "" {
		body["release"] = in.Release
	}
	var d deploymentData
	if err := s.post(ctx, base+"/deployments", body, &d); err != nil {
		return "", err
	}
	return s.wrote(ctx, d, "Apuntado") + "\nSi al final no despliegas: set_deployment_status con id=" + oneLine(d.ID, 40) + " y state=cancelado.", nil
}

func (s *session) setDeploymentStatus(ctx context.Context, in deploymentStateInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id, err := segment(in.ID, "id")
	if err != nil {
		return "", err
	}
	var d deploymentData
	if err := s.post(ctx, base+"/deployments/"+id+"/status", map[string]any{"state": in.State, "note": in.Note, "log_url": in.LogURL}, &d); err != nil {
		return "", err
	}
	said := s.wrote(ctx, d, "Guardado")
	if d.State == "fallido" && !d.Rollback {
		said += "\nEl entorno sigue contando con el último que acabó bien: si este intento lo dejó a medias, vuelve a apuntar aquel @N (rollback_environment pide uno anterior a él). Si jighub pidió la vuelta solo, list_environments la enseña como pedido abierto."
	}
	return said, nil
}

func (s *session) rollbackEnvironment(ctx context.Context, in rollbackInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	name, err := segment(in.Environment, "environment")
	if err != nil {
		return "", err
	}
	var d deploymentData
	if err := s.post(ctx, base+"/environments/"+name+"/rollback", nil, &d); err != nil {
		return "", err
	}
	return s.wrote(ctx, d, "Pedida la vuelta atrás"), nil
}
