// Package webhooks entrega los eventos de jighub a direcciones externas: por proyecto o por organización, firmados con
// HMAC-SHA256 y marca de tiempo, con reintentos de retroceso exponencial (River), historial de entregas y pausa automática
// tras fallos. También da formato Slack, Discord, Teams y Telegram a los mismos eventos. Guía: docs/WEBHOOKS.md.
//
// De dónde salen los eventos: del Hub de notificaciones (`events` de jig vistos por el Watcher: land, incidente, reversión,
// reparo, aprobación), de las corridas del verificador (verde y rojo), y de la conversación (issues, comentarios,
// propuestas) por el gancho de conv. Quien emite no decide a quién llega: lo decide la lista de eventos de cada webhook.
package webhooks

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Tipos de evento. Los nombres son estables: son parte de la API pública.
const (
	Ping             = "ping"
	LandCreated      = "land.created"
	VerifyGreen      = "verify.green"
	VerifyRed        = "verify.red"
	IncidentOpened   = "incident.opened"
	IncidentClosed   = "incident.closed"
	Revert           = "revert"
	HistoryUploaded  = "history.uploaded" // una subida de historia git, entera: no sale un land.created por confirmación
	ReviewConcern    = "review.concern"
	ApprovalPending  = "approval.pending"
	IssueOpened      = "issue.opened"
	IssueClosed      = "issue.closed"
	IssueReopened    = "issue.reopened"
	CommentCreated   = "comment.created"
	ProposalOpened   = "proposal.opened"
	ProposalUpdated  = "proposal.updated"
	ProposalMerged   = "proposal.merged"
	ProposalClosed   = "proposal.closed"
	ProposalReopened = "proposal.reopened"
	ReleasePublished = "release.published"
	CheckReported    = "check.reported"
	PackagePublished = "package.published"
	PackageRetracted = "package.retracted"
	Deployment       = "deployment" // entornos y despliegues (despliegues.go); qué pasó va en `action`
	AnalysisSecurity = "analysis.security"
)

// Wildcard en la lista de eventos de un webhook: todos los tipos, también los que se añadan, menos los que hay que marcar
// (Explicit).
const Wildcard = "*"

// Type describe un tipo de evento para los formularios y la referencia.
type Type struct {
	Name  string
	Label string
	// Exception marca lo que va en la selección por defecto de los formatos de chat: lo que pide atención humana.
	Exception bool
	// Data lista los campos de `data` (para la referencia de la API).
	Data string
}

// Types lista los tipos en el orden en que se muestran.
var Types = []Type{
	{LandCreated, "Entró un land", false, "tx, agent, motive, task, url"},
	{HistoryUploaded, "Se subió historia de git", false, "from, to, url"},
	{VerifyGreen, "El tronco volvió a verde", false, "tip, scope, duration_ms, url"},
	{VerifyRed, "El tronco quedó en rojo", true, "tip, scope, duration_ms, url"},
	{IncidentOpened, "Se abrió un incidente", true, "id, summary, tests, suspects, url"},
	{IncidentClosed, "Se cerró el incidente", true, "id, url"},
	{Revert, "El servidor revirtió un cambio", true, "tx, revert_tx, agent, motive, summary, url"},
	{ReviewConcern, "Reparos de revisión", true, "tx, by, text, url"},
	{ApprovalPending, "Aprobación de zona pendiente", true, "id, agent, motive, trunk, url"},
	{IssueOpened, "Se abrió un issue", false, "number, title, kind, url"},
	{IssueClosed, "Se cerró un issue", false, "number, title, reason, url"},
	{IssueReopened, "Se reabrió un issue", false, "number, title, url"},
	{CommentCreated, "Comentario nuevo", false, "subject {kind, key, title}, comment_id, body, url"},
	{ProposalOpened, "Se abrió una propuesta", false, "number, title, url"},
	{ProposalUpdated, "Se actualizó una propuesta", false, "number, title, url"},
	{ProposalMerged, "Se unió una propuesta", false, "number, title, tx, url"},
	{ProposalClosed, "Se cerró una propuesta", false, "number, title, reason, url"},
	{ProposalReopened, "Se reabrió una propuesta", false, "number, title, url"},
	{ReleasePublished, "Se publicó una versión", false, "name, tx, url"},
	{CheckReported, "Una CI reportó un check", false, "tx, name, state, summary, url"},
	{PackagePublished, "Se publicó un paquete", false, "name, format, version, tx, url"},
	{PackageRetracted, "Se retiró una versión de un paquete", false, "name, format, version, url"},
	{Deployment, "Se pidió o cambió un despliegue", false, "id, environment, action, state, tx, rollback, url"},
	{AnalysisSecurity, "Resultados de seguridad graves nuevos", false, "tx, count, critical, high, tool, url"},
}

// Explicit dice si un tipo solo lo recibe quien lo marca: el comodín no lo incluye. Cuenta fallos de seguridad del código, que
// ve menos gente que el resto, así que un webhook que ya pedía todo no empieza a recibirlo solo. Quien lo marca necesita
// `project.land`.
func Explicit(name string) bool { return name == AnalysisSecurity }

// KnownType dice si es un tipo de evento (o el comodín).
func KnownType(name string) bool {
	if name == Wildcard || name == Ping {
		return true
	}
	for _, t := range Types {
		if t.Name == name {
			return true
		}
	}
	return false
}

// TypeLabel es el nombre que ve la persona.
func TypeLabel(name string) string {
	if name == Ping {
		return "Prueba"
	}
	for _, t := range Types {
		if t.Name == name {
			return t.Label
		}
	}
	return name
}

// ExceptionTypes son los eventos que los formatos de chat reciben por defecto: solo excepciones.
func ExceptionTypes() []string {
	var out []string
	for _, t := range Types {
		if t.Exception {
			out = append(out, t.Name)
		}
	}
	return out
}

// Matches dice si un webhook con esa lista de eventos recibe el tipo.
func Matches(events []string, typ string) bool {
	for _, e := range events {
		if e == typ || e == Wildcard && !Explicit(typ) {
			return true
		}
	}
	return false
}

// Envelope es el cuerpo que se entrega (formato json).
type Envelope struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	CreatedAt time.Time      `json:"created_at"`
	Org       string         `json:"org"`
	Project   *ProjectRef    `json:"project,omitempty"`
	Actor     string         `json:"actor,omitempty"`
	Data      map[string]any `json:"data"`
}

// ProjectRef identifica el proyecto del evento.
type ProjectRef struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Summary es lo que dice un evento en una línea y su detalle, para los formatos de chat.
type Summary struct {
	Title  string
	Detail string
	URL    string
	// Severity: ok (verde), warn (atención) o info; elige el color.
	Severity string
}

func str(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case float64:
		return strconv.FormatInt(int64(v), 10)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	}
	return ""
}

func cut(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}

// Summarize resume un evento.
func Summarize(e Envelope) Summary {
	where := ""
	if e.Project != nil {
		where = e.Org + "/" + e.Project.Slug // dos organizaciones pueden tener proyectos con el mismo nombre visible
	}
	d := e.Data
	s := Summary{URL: str(d, "url"), Severity: "info"}
	switch e.Type {
	case Ping:
		s.Title = "Prueba de webhook de jighub"
		s.Detail = "Si ves esto, la dirección recibe los eventos."
		s.Severity = "ok"
	case LandCreated:
		s.Title = fmt.Sprintf("@%s entró en %s", str(d, "tx"), where)
		s.Detail = cut(str(d, "motive"), 300)
		if a := str(d, "agent"); a != "" {
			s.Detail = a + ": " + s.Detail
		}
	case HistoryUploaded:
		s.Title = fmt.Sprintf("Se subió historia de git a %s: de @%s a @%s", where, str(d, "from"), str(d, "to"))
	case VerifyGreen:
		s.Title = fmt.Sprintf("%s está en verde en @%s", where, str(d, "tip"))
		s.Severity = "ok"
	case VerifyRed:
		s.Title = fmt.Sprintf("%s quedó en rojo en @%s", where, str(d, "tip"))
		s.Severity = "warn"
	case IncidentOpened:
		s.Title = "Incidente abierto en " + where
		s.Detail = cut(str(d, "summary"), 400)
		s.Severity = "warn"
	case IncidentClosed:
		s.Title = "Incidente cerrado en " + where
		s.Severity = "ok"
	case Revert:
		s.Title = fmt.Sprintf("El servidor revirtió @%s en %s", str(d, "tx"), where)
		s.Detail = cut(str(d, "motive")+"\n"+str(d, "summary"), 400)
		s.Severity = "warn"
	case ReviewConcern:
		s.Title = fmt.Sprintf("%s dejó reparos en @%s", str(d, "by"), str(d, "tx"))
		s.Detail = cut(str(d, "text"), 400)
		s.Severity = "warn"
	case ApprovalPending:
		s.Title = fmt.Sprintf("%s espera aprobación en %s", str(d, "id"), where)
		if trunk := str(d, "trunk"); trunk != "" {
			s.Title += " (tronco " + trunk + ")"
		}
		s.Detail = cut(str(d, "motive"), 300)
		s.Severity = "warn"
	case IssueOpened:
		s.Title = fmt.Sprintf("Issue #%s abierto: %s", str(d, "number"), str(d, "title"))
	case IssueClosed:
		s.Title = fmt.Sprintf("Issue #%s cerrado: %s", str(d, "number"), str(d, "title"))
		s.Severity = "ok"
	case IssueReopened:
		s.Title = fmt.Sprintf("Issue #%s reabierto: %s", str(d, "number"), str(d, "title"))
	case CommentCreated:
		who := e.Actor
		if who == "" {
			who = "Alguien"
		}
		s.Title = who + " comentó"
		if sub, ok := d["subject"].(map[string]any); ok {
			if t := str(sub, "title"); t != "" {
				s.Title += " en " + t
			}
		}
		s.Detail = cut(str(d, "body"), 400)
	case ProposalOpened, ProposalUpdated, ProposalMerged, ProposalClosed, ProposalReopened:
		verb := map[string]string{ProposalOpened: "abierta", ProposalUpdated: "actualizada", ProposalMerged: "unida", ProposalClosed: "cerrada", ProposalReopened: "reabierta"}[e.Type]
		s.Title = fmt.Sprintf("Propuesta #%s %s: %s", str(d, "number"), verb, str(d, "title"))
		if e.Type == ProposalMerged {
			s.Severity = "ok"
		}
	case ReleasePublished:
		s.Title = fmt.Sprintf("Versión %s publicada en %s", str(d, "name"), where)
		s.Severity = "ok"
	case PackagePublished:
		s.Title = fmt.Sprintf("Paquete %s@%s publicado desde %s", str(d, "name"), str(d, "version"), where)
		s.Severity = "ok"
	case PackageRetracted:
		s.Title = fmt.Sprintf("Se retiró %s@%s", str(d, "name"), str(d, "version"))
		s.Severity = "warn"
	case CheckReported:
		state := str(d, "state")
		s.Title = fmt.Sprintf("%s: %s en @%s", str(d, "name"), map[string]string{"pending": "pendiente", "success": "pasó", "failure": "falló", "error": "con error"}[state], str(d, "tx"))
		s.Detail = cut(str(d, "summary"), 300)
		switch state {
		case "success":
			s.Severity = "ok"
		case "failure", "error":
			s.Severity = "warn"
		}
	case Deployment:
		summarizeDeployment(&s, d, where)
	case AnalysisSecurity:
		s.Title = "Resultados de seguridad graves nuevos en " + where
		s.Detail = fmt.Sprintf("En @%s: %s en total, %s críticos y %s altos, según «%s».",
			str(d, "tx"), str(d, "count"), str(d, "critical"), str(d, "high"), str(d, "tool"))
		s.Severity = "warn"
	default:
		s.Title = e.Type + " en " + where
	}
	return s
}
