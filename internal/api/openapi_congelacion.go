package api

import "jighub/internal/authz"

// Documentación OpenAPI de las ventanas de congelación (congelacion.go).

func init() {
	g := projectGroup + "/freezes"
	docs["GET "+g] = opDoc{Tag: tProys, Summary: "Ventanas de congelación", Perm: authz.ProjectRead, List: true, Resp: freezeJSON{}, Query: paged(),
		Desc: "Las que rigen y las programadas, la que antes empieza primero. Quién puede saltárselas y los pases abiertos solo van a quien puede meter cambios aquí."}
	docs["POST "+g] = opDoc{Tag: tProys, Summary: "Poner una ventana de congelación", Perm: authz.ProjectSettings, Body: freezeIn{}, Resp: freezeJSON{}, Status: 201,
		Desc: "La pone una persona que administra el proyecto. `trunk` vacío congela todo el proyecto. Sin `starts_at`, desde ahora; dura como mucho 92 días y caben 20 sin acabar (409). `exempt` son hasta 20 personas que pueden meter cambios aquí: cada una abre su pase en la web, con un motivo. Una ventana de un solo tronco no frena a `jig` (ver `blocks_jig`)."}
	docs["DELETE "+g+"/{id}"] = opDoc{Tag: tProys, Summary: "Quitar una ventana de congelación", Perm: authz.ProjectSettings, NoContent: true,
		Desc: "Esté rigiendo o programada. Queda en la auditoría."}
}
