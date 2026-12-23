package api

import "jighub/internal/authz"

// Documentación OpenAPI de las rutas de dependencias (dependencias.go).

const tDeps = "Dependencias"

// depSBOMOut describe lo común de los dos formatos; el documento completo sigue la especificación pedida.
type depSBOMOut struct {
	SPDXVersion string `json:"spdxVersion,omitempty"` // con format=spdx
	BOMFormat   string `json:"bomFormat,omitempty"`   // con format=cyclonedx
}

func init() {
	// La etiqueta va antes de «Referencia», que cierra la lista.
	last := tagDescs[len(tagDescs)-1]
	tagDescs = append(tagDescs[:len(tagDescs)-1:len(tagDescs)-1], struct{ Tag, Desc string }{tDeps, "Paquetes de los archivos de bloqueo, avisos de fallos conocidos y SBOM, del tronco principal."}, last)
	g := projectGroup + "/dependencies"
	for k, v := range map[string]opDoc{
		"GET " + g: {Tag: tDeps, Summary: "Paquetes del proyecto", Public: true, Perm: authz.ProjectRead, List: true, Resp: depPackageJSON{},
			Query: paged(
				Param{Name: "q", In: "query", Type: "string", Desc: "Parte del nombre."},
				Param{Name: "file", In: "query", Type: "string", Desc: "Ruta de un archivo de bloqueo."},
				Param{Name: "ecosystem", In: "query", Type: "string", Desc: "Ecosistema, como sale en `ecosystem`."},
				Param{Name: "license", In: "query", Type: "string", Desc: "Parte de la licencia; `unknown`: los que no la dicen."},
				Param{Name: "declared", In: "query", Type: "boolean", Desc: "`true`: además, en qué manifiestos se pide cada paquete (`declared`) y los pedidos que no están en ningún bloqueo (con `version` vacía)."}),
			Desc: "Un elemento por paquete y archivo de bloqueo. `direct` y `dev` son `null` cuando el formato no lo dice: no lo tomes por «indirecta» ni «de producción». `requires` y `used_by` son «nombre@versión». `license` es la que escribe el archivo de bloqueo (solo package-lock.json 2 y 3 y composer.lock); vacía no significa que no tenga. Con `declared=true` se leen los manifiestos en ese momento (hasta 40 de 256 KiB); si alguno queda fuera, la respuesta lleva `Jighub-Partial: manifests`."},
		"GET " + g + "/status": {Tag: tDeps, Summary: "Estado del cálculo", Public: true, Perm: authz.ProjectRead, Resp: depStatusJSON{},
			Desc: "Hasta qué `@N` se calculó, los archivos leídos y los que fallaron, y de cuándo es la base de fallos. `database` vacía: no hay base y por tanto no hay avisos. `omitted_alerts`: fallos menos graves que no caben en el tope de 5.000 avisos por proyecto; solo sale con `project.land`."},
		"GET " + g + "/alerts": {Tag: tDeps, Summary: "Avisos de fallos", Perm: authz.ProjectLand, List: true, Resp: depAlertJSON{},
			Query: paged(
				Param{Name: "state", In: "query", Type: "string", Enum: []string{"open", "dismissed", "resolved", "all"}, Desc: "Por defecto, `open`."},
				Param{Name: "severity", In: "query", Type: "string", Enum: []string{"critical", "high", "medium", "low", "unknown"}, Desc: "Solo esa gravedad."},
				Param{Name: "file", In: "query", Type: "string", Desc: "Solo los de ese archivo de bloqueo."}),
			Desc: "Los más graves primero. Para arreglar un paquete, súbelo a `upgrade_to` en los archivos de `files`: es la mayor `fixed_in` de sus avisos abiertos; `fixed_in` es solo la de ese fallo. Con `upgrade_closes_all` en falso queda algún fallo sin arreglo publicado. Los dos van solo en los abiertos; `via` dice por qué dependencia directa llega. El aviso pasa a `resolved` cuando el cambio entra al tronco."},
		"GET " + g + "/alerts/{id}": {Tag: tDeps, Summary: "Un aviso de fallos", Perm: authz.ProjectLand, Resp: depAlertJSON{},
			Desc: "Con los mismos campos que en la lista."},
		"POST " + g + "/alerts/{id}/dismiss": {Tag: tDeps, Summary: "Descartar un aviso", Perm: authz.ProjectSettings, Body: depDismissIn{}, NoContent: true,
			Desc: "Con motivo (`reason`, hasta 500 caracteres). Queda en la auditoría."},
		"POST " + g + "/alerts/{id}/reopen": {Tag: tDeps, Summary: "Reabrir un aviso descartado", Perm: authz.ProjectSettings, NoContent: true},
		"GET " + g + "/sbom": {Tag: tDeps, Summary: "Descargar el SBOM", Public: true, Perm: authz.ProjectRead, Resp: depSBOMOut{},
			Query: []Param{{Name: "format", In: "query", Type: "string", Enum: []string{"spdx", "cyclonedx"}, Desc: "Por defecto, `spdx` (SPDX 2.3); `cyclonedx` es CycloneDX."},
				{Name: "change", In: "query", Type: "string", Desc: "El de un @N del tronco principal, leído al pedirlo. Pide token."},
				{Name: "release", In: "query", Type: "string", Desc: "El de una versión, por su etiqueta (`latest`: la última). Pide token; no con `change`."}},
			Desc: "La lista de paquetes en el formato pedido, sin avisos de fallos. Sin `change` ni `release`, la del tronco ya calculada. Con uno de ellos, los archivos se leen de jig en ese momento (hasta 50 archivos y 32 MiB); lo que falte va escrito en el propio documento."},
		"GET " + g + "/review": {Tag: tDeps, Summary: "Dependencias que cambia una propuesta o un @N", Perm: authz.ProjectRead, Resp: depReviewJSON{},
			Query: []Param{{Name: "change", In: "query", Type: "string", Desc: "Un @N (o `proposal`, uno de los dos)."}, {Name: "proposal", In: "query", Type: "integer", Desc: "El número de una propuesta."},
				{Name: "since", In: "query", Type: "string", Desc: "Con `change`: compara desde ese @N anterior, por ejemplo el de la versión publicada."}},
			Desc: "Compara los archivos de bloqueo antes y después: paquetes nuevos (`from` vacío), quitados (`to` vacío) y cambiados de versión. Con `project.land`, además los fallos que trae lo que llega (`added`) y los que arregla lo que se va (`fixed`); sin él, `faults` es falso y van vacíos. Hasta 10 archivos de 8 MiB."},
		"GET " + g + "/dependents": {Tag: tDeps, Summary: "Quién depende de este proyecto", Perm: authz.ProjectRead, Resp: depDependentsJSON{},
			Desc: "Los paquetes que este proyecto publica según sus manifiestos (go.mod, package.json no privado, Cargo.toml, pyproject.toml, composer.json, pom.xml, .csproj con PackageId, .gemspec) y los otros proyectos que los tienen en sus archivos de bloqueo, con la versión. Solo proyectos que puedes leer (hasta 500, y 500 filas). Es por nombre: un paquete público puede llamarse igual."},
		"GET /api/v1/orgs/{org}/dependency-alerts": {Tag: tDeps, Summary: "Avisos de fallos de la organización", Perm: authz.ProjectLand, List: true, Resp: orgDepAlertJSON{},
			Query: paged(Param{Name: "severity", In: "query", Type: "string", Enum: []string{"critical", "high", "medium", "low", "unknown"}, Desc: "Solo esa gravedad."}),
			Desc:  "Los avisos abiertos de los proyectos en los que puedes entrar cambios, los más graves primero (hasta 1.000 de 500 proyectos). De los demás no sale ni se cuenta nada. 403 si no puedes en ninguno. El detalle (archivos, por dónde llega, a qué subir) está en `…/dependencies/alerts/{id}` de cada proyecto."},
		"GET /api/v1/orgs/{org}/dependency-map": {Tag: tDeps, Summary: "Mapa de dependencias entre proyectos", Perm: authz.ProjectRead, Resp: depMapJSON{},
			Query: []Param{{Name: "from", In: "query", Type: "string", Desc: "Proyecto donde empieza un cambio (se repite): `order` trae ese y los que lo usan."}},
			Desc:  "Quién usa a quién entre los proyectos de la organización que puedes leer (hasta 100), por los paquetes de sus manifiestos y archivos de bloqueo y los archivos que los importan (Go, JavaScript y TypeScript, Python y Rust); en qué orden entrar (primero lo usado; los ciclos van marcados) y qué paquetes se declaran con versiones distintas. Se calcula al pedirlo y no ejecuta nada; `partial` dice qué quedó sin mirar. Se cruza por nombre de paquete."},
		"GET /api/v1/orgs/{org}/dependency-usage": {Tag: tDeps, Summary: "Dónde se usa un paquete", Perm: authz.ProjectRead, List: true, Resp: depDependentJSON{},
			Query: paged(Param{Name: "name", In: "query", Type: "string", Desc: "El nombre exacto del paquete (obligatorio)."},
				Param{Name: "ecosystem", In: "query", Type: "string", Desc: "Como sale en `ecosystem`; vacío, cualquiera."},
				Param{Name: "version", In: "query", Type: "string", Desc: "Solo esa versión."}),
			Desc: "En qué archivos de bloqueo de los proyectos de la organización que puedes leer está el paquete (hasta 1.000 filas de 500 proyectos; `Jighub-Partial: usage` si hay más). De los demás no sale ni se cuenta nada. No mira lo que un manifiesto pide sin archivo de bloqueo."},
	} {
		docs[k] = v
	}
}
