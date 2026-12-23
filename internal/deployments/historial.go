package deployments

// El historial de decisiones sobre despliegues (vistos buenos, rechazos, esperas saltadas, caducados y sustituidos), para verlo
// y para llevárselo en CSV.

import (
	"context"
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// MaxExport son las decisiones que caben en una descarga.
const MaxExport = 5000

// Decision es una línea del historial.
type Decision struct {
	ID          int64
	Deployment  uuid.UUID
	Environment string
	Tx          uint64
	Kind        string // approve | reject | skip | expire | supersede
	By, Token   string
	Note        string
	At          time.Time
	RequestedBy string
	Agent       bool // lo pidió un agente
	RequestedAt time.Time
}

// Decisions es una página del historial, lo más nuevo primero, de todos los entornos o de uno. before es el ID del último ya
// visto (0: desde el principio); next, el que hay que pasar para seguir (0 si no quedan).
func (s *Service) Decisions(ctx context.Context, p store.Project, env *uuid.UUID, before int64, limit int) (out []Decision, next int64, err error) {
	if limit <= 0 || limit > MaxExport {
		limit = PageSize
	}
	arg := store.ListDeploymentDecisionsParams{ProjectID: p.ID, EnvironmentID: env, MaxRows: int32(limit) + 1}
	if before > 0 {
		arg.BeforeID = &before
	}
	rows, err := s.q.ListDeploymentDecisions(ctx, arg)
	if err != nil {
		return nil, 0, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next = rows[limit-1].ID
	}
	for _, r := range rows {
		kind := r.Kind
		if kind == "" { // apuntado antes de que se guardara qué fue
			kind = DecisionApprove
			if r.State == StateRejected {
				kind = DecisionReject
			}
		}
		out = append(out, Decision{ID: r.ID, Deployment: r.DeploymentID, Environment: r.Environment, Tx: uint64(r.Tx), Kind: kind, By: r.Actor,
			Token: r.TokenName, Note: r.Note, At: r.CreatedAt.Time, RequestedBy: r.RequestedBy, Agent: r.RequestedAgent, RequestedAt: r.RequestedAt.Time})
	}
	return out, next, nil
}

var decisionNames = map[string]string{DecisionApprove: "visto bueno", DecisionReject: "rechazo", DecisionSkip: "espera saltada",
	DecisionExpire: "caducado", DecisionSupersede: "sustituido"}

// DecisionName es la decisión en una palabra, como se lee.
func DecisionName(kind string) string {
	if n := decisionNames[kind]; n != "" {
		return n
	}
	return kind
}

// cell deja un texto en una línea, sin lo que no se ve y sin que una hoja de cálculo lo tome por fórmula.
func cell(s string) string {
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

// WriteDecisionsCSV escribe el historial en una tabla. Las horas van en UTC.
func WriteDecisionsCSV(w io.Writer, list []Decision) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"fecha_utc", "entorno", "cambio", "decision", "por", "token", "nota", "pedido_por", "pedido_por_agente", "pedido_utc", "despliegue"}); err != nil {
		return err
	}
	for _, d := range list {
		agent := "no"
		if d.Agent {
			agent = "sí"
		}
		line := []string{d.At.UTC().Format(time.RFC3339), d.Environment, strconv.FormatUint(d.Tx, 10), DecisionName(d.Kind), d.By, d.Token, d.Note,
			d.RequestedBy, agent, d.RequestedAt.UTC().Format(time.RFC3339), d.Deployment.String()}
		for i := range line {
			line[i] = cell(line[i])
		}
		if err := cw.Write(line); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
