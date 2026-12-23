package api

import "jighub/internal/authz"

// Documentación OpenAPI de las ventanas de congelación (congelacion.go).

func init() {
	g := projectGroup + "/freezes"
	docs["GET "+g] = opDoc{Tag: tProys, Summary: "Ventanas de congelación", Perm: authz.ProjectRead, List: true, Resp: freezeJSON{}, Query: paged(),
		Desc: "Las que rigen y las programadas, la que antes empieza primero. Quién puede saltárselas y los pases abiertos solo van a quien puede meter cambios aquí. Si jig aplica las ventanas, `jig_pending` marca la que aún no tiene y `removing` la quitada que jig aún no confirmó."}
	docs["POST "+g] = opDoc{Tag: tProys, Summary: "Poner una ventana de congelación", Perm: authz.ProjectSettings, Body: freezeIn{}, Resp: freezeJSON{}, Status: 201,
		Desc: "La pone una persona que administra el proyecto. `trunk` vacío congela todo el proyecto. Sin `starts_at`, desde ahora; dura como mucho 92 días y caben 20 sin acabar (409). `exempt` son hasta 20 personas que pueden meter cambios aquí: cada una abre su pase en la web, con un motivo. Si el jig de la instalación aplica las ventanas, frena también a `jig`; si no contesta, la ventana se guarda con `jig_pending` y se le reintenta. Con uno anterior, la de un solo tronco frena a `jig` solo si distingue troncos en sus permisos (ver `blocks_jig`). Una de todo el proyecto deja subir versiones de propuestas, sin unirlas, solo si el jig de la instalación las deja fuera de la ventana (`proposals_open`); sin eso se cierran también."}
	post := docs["POST "+g]
	post.Desc += " Con `weekly` se repite cada semana a la misma hora (UTC): dura como mucho 6 días y quitarla acaba la serie."
	docs["POST "+g] = post
	docs["DELETE "+g+"/{id}"] = opDoc{Tag: tProys, Summary: "Quitar una ventana de congelación", Perm: authz.ProjectSettings, NoContent: true,
		Desc: "Esté rigiendo o programada. Queda en la auditoría. Si jig aún no la quitó, sigue saliendo en la lista con `removing`."}
}
