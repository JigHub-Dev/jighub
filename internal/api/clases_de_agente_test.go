package api_test

import (
	"strings"
	"testing"

	"jighub/internal/api"
)

// everyRoute arma la API con todas las herramientas puestas, para que registre todas sus rutas; no toca la base de datos.
func everyRoute() []string {
	a := api.New(api.Deps{BaseURL: "https://hub.example.com", Version: "test"})
	a.SetIssues(api.IssueTools{})
	a.SetTools(api.Tools{})
	a.SetProposals(api.ProposalTools{})
	a.SetForks(api.ForkTools{})
	a.SetProjectExports(api.ProjectExportTools{})
	a.SetReleases(api.ReleaseTools{})
	a.SetPackages(api.PackageTools{})
	a.SetBoards(api.BoardTools{})
	a.SetAutomations(api.AutomationTools{})
	a.SetChecks(api.CheckTools{})
	a.SetSecrets(nil)
	a.SetCommunity(api.CommunityTools{})
	a.SetWiki(api.WikiTools{})
	a.SetDeployments(api.DeploymentTools{})
	a.SetSites(api.SiteTools{})
	a.SetIssueFiles(api.IssueFileTools{})
	a.SetIssueImages(api.IssueImageTools{})
	a.SetDesign(nil)
	return a.Routes()
}

// Ninguna ruta que escribe nace sin decir qué puede hacer con ella un agente (clases_de_agente.go).
func TestCadaEscrituraTieneClaseDeAgente(t *testing.T) {
	left := map[string]bool{}
	for route := range api.AgentClasses {
		left[route] = true
	}
	for _, route := range everyRoute() {
		if strings.HasPrefix(route, "GET ") {
			continue
		}
		delete(left, route)
		switch api.AgentClasses[route] {
		case api.AgentFree, api.AgentReversible, api.AgentHarden, api.AgentNever:
		default:
			t.Errorf("%s escribe y no tiene clase de agente: añádela a AgentClasses (libre, reversible, solo endurece o solo persona)", route)
		}
	}
	for route := range left {
		t.Errorf("%s está en AgentClasses y no es una ruta que escriba", route)
	}
}
