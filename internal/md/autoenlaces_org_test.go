package md

import (
	"fmt"
	"strings"
	"testing"
)

func TestMergeAutolinksGanaElProyecto(t *testing.T) {
	own := []Autolink{{Prefix: "JIRA-", URL: "https://proyecto.example/<num>"}}
	org := []Autolink{{Prefix: "JIRA-", URL: "https://org.example/<num>"}, {Prefix: "CRM-", URL: "https://org.example/crm/<num>"}}
	got := AutolinkText("JIRA-1 y CRM-2", MergeAutolinks(own, org))
	if !strings.Contains(got, "https://proyecto.example/1") || !strings.Contains(got, "https://org.example/crm/2") || strings.Contains(got, "https://org.example/1") {
		t.Errorf("mezcla: %s", got)
	}
	if MergeAutolinks(nil, nil) != nil {
		t.Error("sin reglas tiene que quedar sin reglas")
	}
}

// Con los dos topes llenos se pintan todas: las del proyecto y las de la organización.
func TestAutolinksDeProyectoYOrganizacionCaben(t *testing.T) {
	var own, org []Autolink
	var text strings.Builder
	for i := range MaxAutolinks {
		own = append(own, Autolink{Prefix: fmt.Sprintf("P%c-", 'A'+i), URL: "https://p.example/<num>"})
		fmt.Fprintf(&text, "P%c-1 ", 'A'+i)
	}
	for i := range MaxOrgAutolinks {
		org = append(org, Autolink{Prefix: fmt.Sprintf("O%c-", 'A'+i), URL: "https://o.example/<num>"})
		fmt.Fprintf(&text, "O%c-1 ", 'A'+i)
	}
	if n := strings.Count(AutolinkText(text.String(), MergeAutolinks(own, org)), "<a "); n != MaxAutolinks+MaxOrgAutolinks {
		t.Errorf("enlaces: %d", n)
	}
}
