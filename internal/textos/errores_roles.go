package textos

import "jighub/internal/idioma"

// erroresDeRoles son las frases que nombran un rol entre comillas. Lo citado no se traduce (suele ser algo de la persona),
// así que van una por rol: «jh que-puedo» en inglés le decía a un agente que le faltaba el rol «Mantenedor».
func erroresDeRoles() []avisoFrase {
	var out []avisoFrase
	for _, r := range []idioma.Texto{OrgBRolLector, OrgBRolContribuidor, OrgBRolMantenedor, OrgBRolDueno} {
		en, es := r.En(idioma.EN), r.En(idioma.ES)
		out = append(out,
			avisoES("Besides, your account lacks the “"+en+"” role or higher: the project owner changes it.", "Además, a tu cuenta le falta el rol «"+es+"» o más: lo cambia quien es dueño del proyecto."),
			avisoES("Besides, your account lacks the “"+en+"” role or higher: an owner of the organization changes it.", "Además, a tu cuenta le falta el rol «"+es+"» o más: lo cambia un dueño de la organización."),
			avisoES("It needs the “"+en+"” role or higher.", "Hace falta el rol «"+es+"» o más."),
		)
	}
	return out
}
