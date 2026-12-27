package terminal

// `jh org entornos`.

import (
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (p *peticion) orgEntornos() error {
	org := strings.TrimSpace(p.args[0])
	if org == "" || org == "." || org == ".." {
		return uso("Falta la organización.")
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, "/api/v1/orgs/"+url.PathEscape(org)+"/environments", q, "No hay entornos.", func(e struct {
		Project          string    `json:"project"`
		Environment      string    `json:"environment"`
		Tx               uint64    `json:"tx"`
		DeployedBy       string    `json:"deployed_by"`
		DeployedAt       time.Time `json:"deployed_at"`
		AwaitingApproval int       `json:"awaiting_approval"`
		RunningTx        uint64    `json:"running_tx"`
		TrunkTip         uint64    `json:"trunk_tip"`
		Locked           bool      `json:"locked"`
		LockReason       string    `json:"lock_reason"`
	}) {
		que := p.tr("nada todavía")
		if e.Tx > 0 {
			desde := ""
			if !e.DeployedAt.IsZero() {
				desde = ", " + e.DeployedAt.UTC().Format(time.DateOnly)
			}
			que = "@" + strconv.FormatUint(e.Tx, 10) + " (" + linea(e.DeployedBy) + desde + ")"
		}
		var extra []string
		if e.TrunkTip > e.Tx {
			extra = append(extra, p.tr("la punta va en @")+strconv.FormatUint(e.TrunkTip, 10))
		}
		if e.RunningTx > 0 {
			extra = append(extra, p.tr("en curso @")+strconv.FormatUint(e.RunningTx, 10))
		}
		if e.AwaitingApproval > 0 {
			extra = append(extra, strconv.Itoa(e.AwaitingApproval)+" esperan visto bueno")
		}
		if e.Locked {
			extra = append(extra, "bloqueado: "+linea(e.LockReason))
		}
		p.di("%s", partes(linea(e.Project), linea(e.Environment), que, strings.Join(extra, ", ")))
	})
}
