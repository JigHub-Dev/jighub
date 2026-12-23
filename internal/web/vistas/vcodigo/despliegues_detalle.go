package vcodigo

import (
	"jighub/internal/deployments"
	"jighub/internal/web/vistas/vbase"
)

// DeploymentPageVM es la página de un despliegue.
type DeploymentPageVM struct {
	vbase.Page
	Base   string
	D      deployments.Deployment
	Open   *DeployRow // si sigue abierto, con lo que quien mira puede hacer
	Events []deployments.Event
}
