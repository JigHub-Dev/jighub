package vrevision

import (
	"context"
	"jighub/internal/approvals"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
	"time"
)

// ApprovalRow es una aprobación de zona con lo que hace falta para decidir.
type ApprovalRow struct {
	jigd.Approval
	Trunk    string // donde espera; vacío es principal
	At       time.Time
	Mine     bool // el visitante es el autor o responde en persona por el agente: no puede decidirla
	Withdraw bool // es en parte suyo y puede escribir: puede retirarlo
	// Solo sugirió y no hay nadie más: puede aprobarlo (BySuggestion) o todavía no y por qué (SuggesterWhy).
	BySuggestion bool
	SuggesterWhy string
	Decided      bool
	StateTxt     string
	ZoneNames    []string
	Matched      []string // rutas que dispararon la zona (hasta 12 por zona)
	MoreMatched  int
	DecidedBy    string // quien decidió: la persona autenticada si la hay, si no quien lo declaró
	DecidedAt    time.Time
	Reason       string
	Proposal     int  // la propuesta cuya unión retuvo jig: en ella se ve el contenido; 0 si no viene de ninguna
	Visible      bool // jigd da el contenido de lo retenido (sin propuesta): se enlaza a sus cambios
}

// ApprovalsVM es el dato de la pantalla Aprobaciones.
type ApprovalsVM struct {
	vbase.Page
	Pending    []ApprovalRow
	Decided    []ApprovalRow
	Counts     jigd.ApprovalCounts
	Policy     *jigd.ApprovalPolicy
	CanApprove bool
	// Incomplete: no se pudieron leer las de los troncos que no son principal.
	Incomplete bool
	Outsider   bool
	Result     string // aprobada | rechazada | retirada | ya | tarde | retirada-antes | motivo (tras decidir)
}

// Key distingue la fila entre troncos: cada uno tiene su A1.
func (row ApprovalRow) Key() string { return approvals.Subject(row.Trunk, row.ID) }

// fillDecision completa lo de una aprobación ya decidida: el estado en palabras, quién decidió, cuándo y con qué motivo.
func (row *ApprovalRow) FillDecision() {
	row.Decided = true
	es := idioma.Con(context.Background(), string(idioma.ES))
	row.StateTxt = stateTxt(es, row.State, row.Tx)
	if d := row.Decision; d != nil {
		row.DecidedBy, row.Reason = vbase.FirstNonEmpty(d.Human, d.By), d.Reason
		if approvals.Withdrawn(row.Approval) {
			row.StateTxt, row.Reason = textos.RevisionAgentesAprobEstadoRetirada.T(es), ""
		}
		if d.Time > 0 {
			row.DecidedAt = time.UnixMilli(d.Time)
		}
	}
}

// StateLabel es el estado en palabras en el idioma de quien mira; StateTxt es siempre el español.
func (row ApprovalRow) StateLabel(ctx context.Context) string {
	if row.Decision != nil && approvals.Withdrawn(row.Approval) {
		return textos.RevisionAgentesAprobEstadoRetirada.T(ctx)
	}
	return stateTxt(ctx, row.State, row.Tx)
}

func stateTxt(ctx context.Context, s string, tx *uint64) string {
	switch strings.ToLower(s) {
	case "approved":
		return textos.RevisionAgentesAprobEstadoEntrando.T(ctx)
	case "landed":
		if tx != nil {
			return textos.RevisionAgentesAprobEstadoEntroComo.T(ctx, "@"+strconv.FormatUint(*tx, 10))
		}
		return textos.RevisionAgentesAprobEstadoEntro.T(ctx)
	case "rejected":
		return textos.RevisionAgentesAprobEstadoRechazada.T(ctx)
	case "blocked":
		return textos.RevisionAgentesAprobEstadoBloqueada.T(ctx)
	}
	return s
}
