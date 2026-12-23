package api

import "jighub/internal/authz"

// Documentación OpenAPI de las dependencias entre propuestas (propuestas_depende.go).

func init() {
	pathParamDocs["on"] = "Número de la propuesta de la que depende."
	g := projectGroup + "/proposals/{number}/dependencies"
	docs["GET "+g] = opDoc{Tag: tProps, Summary: "De qué propuestas depende y cuáles la esperan", Public: true, Perm: authz.ProjectRead, Resp: propDependenciesJSON{},
		Desc: "`blocked` en `true`: alguna de `depends_on` no está dentro y esta no se puede unir. Una que entró y se revirtió (también por el verificador) sale con `state` `reverted` y no cuenta como dentro; revertir la reversión la vuelve a contar."}
	docs["PUT "+g+"/{on}"] = opDoc{Tag: tProps, Summary: "Hacer que una propuesta dependa de otra", Perm: authz.ProjectComment, Resp: propDependenciesJSON{},
		Desc: "La propuesta `{number}` no entra antes que la `{on}`, sin estar hecha sobre ella. Del mismo proyecto, 10 como mucho; no se admite un círculo, tampoco a través de una cadena. Lo cambia quien la propuso (o responde por su agente) o quien puede unir (403). Repetirlo no cambia la lista."}
	docs["DELETE "+g+"/{on}"] = opDoc{Tag: tProps, Summary: "Quitar una dependencia", Perm: authz.ProjectComment, Resp: propDependenciesJSON{},
		Desc: "La quita quien la propuso o quien puede unir. La que puso quien puede unir solo la quita quien puede unir, y un agente solo quita las que puso él: la de una persona u otro agente, o la que repitió después alguien que no es él, la quita una persona (403). Sin constar quién, las dos cosas."}
}
