package issueimport

import (
	"strings"
	"testing"

	"jighub/internal/issues"
)

func TestCSVJiraResolutionAndAttachments(t *testing.T) {
	f := mustCSV(t, "Summary,Status,Resolution,Attachment,Attachment\n"+
		"Uno,Done,Won't Do,\"01/Jan/24;ana;pantalla [1].png;https://jira.example/secure/attachment/1/p.png\",javascript:alert(1)\n"+
		"Dos,Done,Done,,\n")
	table, err := f.table(f.Propose(), csvNow())
	if err != nil || len(table.rows) != 2 {
		t.Fatalf("filas: %+v %v", table.rows, err)
	}
	a, b := table.rows[0], table.rows[1]
	if a.reason != issues.NotPlanned || b.reason != issues.Resolved {
		t.Errorf("motivos: %q %q", a.reason, b.reason)
	}
	if !strings.Contains(a.attachments, "[`pantalla (1).png`](https://jira.example/secure/attachment/1/p.png)") || strings.Contains(a.attachments, "javascript") || b.attachments != "" {
		t.Errorf("adjuntos: %q %q", a.attachments, b.attachments)
	}
}
