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
				Param{Name: "ecosystem", In: "query", Type: "string", Desc: "Ecosistema, como sale en `ecosystem`."}),
			Desc: "Un elemento por paquete y archivo de bloqueo. `direct` y `dev` son `null` cuando el formato no lo dice: no lo tomes por «indirecta» ni «de producción». `requires` y `used_by` son «nombre@versión»."},
		"GET " + g + "/status": {Tag: tDeps, Summary: "Estado del cálculo", Public: true, Perm: authz.ProjectRead, Resp: depStatusJSON{},
			Desc: "Hasta qué `@N` se calculó, los archivos leídos y los que fallaron, y de cuándo es la base de fallos. `database` vacía: no hay base y por tanto no hay avisos. `omitted_alerts`: fallos menos graves que no caben en el tope de 5.000 avisos por proyecto; solo sale con `project.land`."},
		"GET " + g + "/alerts": {Tag: tDeps, Summary: "Avisos de fallos", Perm: authz.ProjectLand, List: true, Resp: depAlertJSON{},
			Query: paged(
				Param{Name: "state", In: "query", Type: "string", Enum: []string{"open", "dismissed", "resolved", "all"}, Desc: "Por defecto, `open`."},
				Param{Name: "severity", In: "query", Type: "string", Enum: []string{"critical", "high", "medium", "low", "unknown"}, Desc: "Solo esa gravedad."}),
			Desc: "Los más graves primero. Para arreglar un paquete, súbelo a `upgrade_to` en los archivos de `files`: es la mayor `fixed_in` de sus avisos abiertos; `fixed_in` es solo la de ese fallo. Con `upgrade_closes_all` en falso queda algún fallo sin arreglo publicado. Los dos van solo en los abiertos; `via` dice por qué dependencia directa llega. El aviso pasa a `resolved` cuando el cambio entra al tronco."},
		"POST " + g + "/alerts/{id}/dismiss": {Tag: tDeps, Summary: "Descartar un aviso", Perm: authz.ProjectSettings, Body: depDismissIn{}, NoContent: true,
			Desc: "Con motivo (`reason`, hasta 500 caracteres). Queda en la auditoría."},
		"POST " + g + "/alerts/{id}/reopen": {Tag: tDeps, Summary: "Reabrir un aviso descartado", Perm: authz.ProjectSettings, NoContent: true},
		"GET " + g + "/sbom": {Tag: tDeps, Summary: "Descargar el SBOM", Public: true, Perm: authz.ProjectRead, Resp: depSBOMOut{},
			Query: []Param{{Name: "format", In: "query", Type: "string", Enum: []string{"spdx", "cyclonedx"}, Desc: "Por defecto, `spdx` (SPDX 2.3); `cyclonedx` es CycloneDX."}},
			Desc:  "La lista de paquetes en el formato pedido, sin avisos de fallos."},
	} {
		docs[k] = v
	}
}
