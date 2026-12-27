package onboarding

import (
	"context"
	"strings"

	"jighub/internal/terminalid"
	"jighub/internal/textos"
)

// RemoteSteps son las órdenes para trabajar desde una máquina que no es la de jigd: instalar jig, `jig login`, `jig clone` y el ciclo
// de siempre sobre la copia (secciones «El cliente jig por red» y «Descubrimiento de proyecto» del protocolo de jig). `site` es la
// dirección de jighub, que sirve el instalador, y `server` la de jigd. `page` es la ruta del proyecto en jighub («/organización/
// proyecto»). Sin proyecto van solo los pasos que se hacen una vez por máquina.
func RemoteSteps(site, server, page, jigdProject string) []Step {
	return RemoteStepsIn(textos.EntregaAES(), site, server, page, jigdProject)
}

// RemoteStepsIn es RemoteSteps en el idioma de ctx.
func RemoteStepsIn(ctx context.Context, site, server, page, jigdProject string) []Step {
	steps := []Step{
		{Title: textos.EntregaDStepInstall.T(ctx), Command: "curl -fsSL " + strings.TrimRight(site, "/") + "/install.sh | sh",
			Note: textos.EntregaDStepInstallNote.T(ctx)},
		{Title: textos.EntregaDStepPath.T(ctx), Command: `export PATH="$HOME/.jig/bin:$PATH"`,
			Note: textos.EntregaDStepPathNote.T(ctx)},
		{Title: textos.EntregaDStepLogin.T(ctx), Command: "jig login " + server,
			Note: textos.EntregaDStepLoginNote.T(ctx, terminalid.Nombre)},
	}
	if jigdProject == "" {
		steps[2].Note = textos.EntregaDStepLoginFirst.T(ctx) // sin proyecto no hay paso siguiente del que hablar
		return steps
	}
	return append(steps,
		Step{Title: textos.EntregaDStepClone.T(ctx), Command: "jig clone " + cloneTarget(server, jigdProject),
			Note: textos.EntregaDStepCloneNote.T(ctx)},
		Step{Title: textos.EntregaDStepFolder.T(ctx),
			Command: `cd "$(jig --server ` + server + ` --project ` + jigdProject + ` start "` + textos.EntregaDTaskPlaceholder.T(ctx) + `" | head -1)"`,
			Note:    textos.EntregaDStepFolderNote.T(ctx)},
		Step{Title: textos.EntregaDStepSync.T(ctx), Command: "jig sync", Note: textos.EntregaDStepSyncNote.T(ctx)},
		Step{Title: textos.EntregaDStepLand.T(ctx), Command: `jig land "` + textos.EntregaDLandPlaceholder.T(ctx) + `"`,
			Note: textos.EntregaDStepLandNote.T(ctx, terminalid.Nombre, strings.TrimPrefix(page, "/"))},
		Step{Title: textos.EntregaDStepRelease.T(ctx), Command: "jig release"})
}

// FolderStepsIn son las órdenes para tener el proyecto en una carpeta de jig sin entrar cambios: instalar jig, el PATH,
// traerlo y pedir la carpeta. `open` es que se clona sin cuenta; si no, antes hay que entrar.
func FolderStepsIn(ctx context.Context, site, server, jigdProject string, open bool) []Step {
	all := RemoteStepsIn(ctx, site, server, "", jigdProject)
	if open {
		return append(all[:2:2], all[3:5]...)
	}
	all[2].Note = textos.EntregaDStepLoginPropose.T(ctx) // la de RemoteStepsIn explica cómo entrar cambios
	return all[:5:5]
}

// ProposeSteps son las órdenes para proponer lo cambiado en una carpeta de jig sin poder entrar cambios. `project` es
// «organización/proyecto».
func ProposeSteps(site, project string) []Step {
	return ProposeStepsIn(textos.EntregaAES(), site, project)
}

// ProposeStepsIn es ProposeSteps en el idioma de ctx.
func ProposeStepsIn(ctx context.Context, site, project string) []Step {
	site = strings.TrimRight(site, "/")
	jh := terminalid.Nombre
	return []Step{
		{Title: textos.EntregaDStepInstallJh.T(ctx, jh), Command: "curl -fsSL " + site + "/jh/install.sh | sh",
			Note: textos.EntregaDStepInstallJhNote.T(ctx, jh)},
		{Title: textos.EntregaDStepEnter.T(ctx), Command: jh + " entrar " + site,
			Note: textos.EntregaDStepEnterNote.T(ctx, jh, site)},
		{Title: textos.EntregaDStepPropose.T(ctx),
			Command: jh + " propuesta abrir " + project + ` --titulo "` + textos.EntregaDProposeTitle.T(ctx) + `" --texto "` + textos.EntregaDProposeText.T(ctx) + `" --carpeta .`,
			Note:    textos.EntregaDStepProposeNote.T(ctx)},
	}
}

// ForkIn cambia, en un derivado, la nota del paso de entrar: lo que entra no llega a `origin` («organización/proyecto»)
// hasta que se propone, y quien derivó no necesita otro rol.
func (g *Guide) ForkIn(ctx context.Context, origin string) {
	for i := range g.Work {
		if g.Work[i].Title == textos.EntregaDStepLand.T(ctx) {
			g.Work[i].Note = textos.EntregaDStepLandForkNote.T(ctx, origin)
		}
	}
}

// ByNet cambia las órdenes de quien trabaja en la máquina de jigd por las de cualquier otra: con jig abierto por red valen en
// las dos, y en una instalación con contenedores son las únicas.
func (g *Guide) ByNet(site, server, page, jigdProject string) {
	g.ByNetIn(textos.EntregaAES(), site, server, page, jigdProject)
}

// ByNetIn es ByNet en el idioma de ctx.
func (g *Guide) ByNetIn(ctx context.Context, site, server, page, jigdProject string) {
	g.Work = RemoteStepsIn(ctx, site, server, page, jigdProject)
	if g.Config != nil {
		g.Config.Steps[0].Command = "jig --server " + server + " --project " + jigdProject + " start \"" + textos.EntregaDFirstTomlTask.T(ctx) + "\""
	}
}

// CloneCommand es la orden que copia un proyecto a la máquina de quien la pega.
func CloneCommand(site, server, page, jigdProject string) string {
	return "jig clone " + cloneTarget(server, jigdProject)
}

// cloneTarget es lo que se le da a `jig clone`: la dirección de jigd con el nombre que el proyecto tiene allí. No va la de la
// página (`/organización/proyecto`): jig le pregunta a jighub cómo se llama y, si su sesión es anterior al proyecto, no la renueva
// ante ese «no existe» (jig @545). Con el nombre, jigd la renueva y un proyecto recién creado se clona a la primera.
func cloneTarget(server, jigdProject string) string {
	return server + "/" + jigdProject
}
