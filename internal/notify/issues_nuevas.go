package notify

// El resumen del día de issues nuevas para quien mantiene (docs/diseno/AVISO-DE-ISSUE-NUEVA.md). Lleva solo los números: el
// título se lee en el proyecto, donde los permisos y las ediciones ya valen.

import (
	"context"
	"encoding/json"
	"path"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// maxListed es cuántos números caben en el título; el resto se cuenta.
const maxListed = 5

// IssueDigest es el detalle de la fila del resumen.
type IssueDigest struct {
	Numbers []int `json:"numeros"`
}

// issueGroup es la clave de la fila abierta: una por proyecto y día.
func issueGroup(project uuid.UUID, day string) string {
	return "issues:" + project.String() + ":" + day
}

// IssueDigestTitle es la frase del resumen: «3 issues nuevas: #4, #5, #6».
func IssueDigestTitle(d IssueDigest) string {
	var list []string
	for i, n := range d.Numbers {
		if i == maxListed {
			list = append(list, "…")
			break
		}
		list = append(list, "#"+strconv.Itoa(n))
	}
	what := strconv.Itoa(len(d.Numbers)) + " issues nuevas"
	if len(d.Numbers) == 1 {
		what = "1 issue nueva"
	}
	return what + ": " + strings.Join(list, ", ")
}

func (h *Hub) upsertIssueDigest(ctx context.Context, q store.Querier, d Delivery, ev Event, row store.Event) error {
	var cur IssueDigest
	switch old, err := q.GetOpenDigest(ctx, store.GetOpenDigestParams{UserID: d.User, GroupKey: d.Group}); {
	case err == nil:
		_ = json.Unmarshal(old.Detail, &cur)
	case !isNoRows(err):
		return err // sin saber lo que llevaba no se reescribe: se perdería la cuenta
	}
	n := 0
	switch v := ev.Data["number"].(type) {
	case int:
		n = v
	case float64: // el evento ya pasó por la cola
		n = int(v)
	}
	cur.Numbers = append(cur.Numbers, n)
	raw, err := json.Marshal(cur)
	if err != nil {
		return err
	}
	// El enlace del evento es el del issue, y ahí lleva mientras el resumen tenga solo ese; con más, a la lista.
	href := ev.Href
	if href != "" && len(cur.Numbers) > 1 {
		href = path.Dir(href)
	}
	pid := ev.Project.ID
	_, err = q.UpsertIssueDigest(ctx, store.UpsertIssueDigestParams{
		UserID: d.User, ProjectID: &pid, EventID: &row.ID, GroupKey: d.Group, Title: IssueDigestTitle(cur), Href: href, Detail: raw,
	})
	return err
}
