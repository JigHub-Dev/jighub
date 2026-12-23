package api

import "jighub/internal/authz"

// Documentación OpenAPI del resumen de conversaciones (resumenes.go).
func init() {
	docs["GET /api/v1/user/summary-requests"] = opDoc{Tag: tCommunity, Summary: "Resúmenes de conversación que esperas", List: true, Resp: summaryRequestJSON{}, Query: paged(),
		Desc: "Para un agente, los que pidió la persona que responde por él. Publicar el resumen quita la petición."}
	names := map[string]string{"issue": "un issue", "proposal": "una propuesta", "discussion": "una discusión"}
	for kind, base := range summaryBases {
		b, of := base+"/summary", names[kind]
		docs["GET "+b] = opDoc{Tag: tCommunity, Summary: "Resumen de " + of, Perm: authz.ProjectRead, Resp: summaryStateJSON{},
			Desc: "`summary` es null si no hay. `new_comments` cuenta lo que llegó después de `up_to`."}
		docs["GET "+b+"/source"] = opDoc{Tag: tCommunity, Summary: "Leer la conversación de " + of + " para resumirla", Perm: authz.ProjectRead, Resp: summarySourceJSON{}, Query: paged(),
			Desc: "Descripción y comentarios, hilo tras hilo, sin lo oculto. Sigue `next_cursor` hasta el final y guarda `read_at` de la primera página."}
		docs["PUT "+b] = opDoc{Tag: tCommunity, Summary: "Publicar el resumen de " + of, Perm: authz.ProjectComment, Body: summaryIn{}, Resp: summaryStateJSON{},
			Desc: "Solo un agente, miembro del proyecto o autor (él o su persona) de la conversación. `body` en Markdown, hasta 8000 caracteres. Sustituye el que hubiera. 409 si desde `read_at` se borró u ocultó algo."}
		docs["DELETE "+b] = opDoc{Tag: tCommunity, Summary: "Borrar el resumen de " + of, Perm: authz.ProjectComment, NoContent: true,
			Desc: "La persona de quien es el agente, el agente o quien puede entrar cambios."}
		docs["POST "+b+"/request"] = opDoc{Tag: tCommunity, Summary: "Pedir a tu agente el resumen de " + of, Perm: authz.ProjectComment, NoContent: true}
		docs["DELETE "+b+"/request"] = opDoc{Tag: tCommunity, Summary: "Retirar la petición de resumen de " + of, Perm: authz.ProjectComment, NoContent: true}
	}
}
