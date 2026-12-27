package textos

// Lo que jig y jighub escriben solos en la historia (el motivo, la tarea y las notas de un cambio) queda guardado en el idioma
// en que se escribió y no se toca: la web lo enseña en el de quien mira. Solo se reconoce la frase entera que genera el
// programa; lo que escribió una persona o un agente, también lo que va dentro de esas frases, sale como está.

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"jighub/internal/idioma"
)

// Lo que jig guarda, siempre en español. Son las formas de su tabla de textos guardados.
var (
	historiaInjertoRango = plantilla("%s (graft of %s..%s)", "%s (injerto de %s..%s)")
	historiaInjerto      = plantilla("%s (graft of %s)", "%s (injerto de %s)")
	historiaRevierte     = plantilla("%s (reverts @%s)", "%s (revierte @%s)")
	historiaResolutor    = plantilla("%s[resolved by the resolver (%s): clash in %s]", "%s[resuelto por el resolutor (%s): choque en %s]")
	historiaReparado     = plantilla("repaired after revert @%s: %s", "reparado tras la reversión @%s: %s")
	historiaDeGit        = plantilla("imported from git (%s @ %s): %s", "importación desde git (%s @ %s): %s")
	historiaRevertido    = plantilla("reverted: %s (@%s: %s)", "revertido: %s (@%s: %s)")
	// Recortado a su tope, sin el paréntesis final.
	historiaRevertidoCorto = plantilla("reverted: %s (@%s: %s", "revertido: %s (@%s: %s")
	historiaImportacion    = plantilla("initial import", "importación inicial")
	historiaCreado         = plantilla("project created", "proyecto creado")
	historiaSinMotivo      = plantilla("(no reason)", "(sin motivo)")
	historiaSinMensaje     = plantilla("(no message)", "(sin mensaje)")
	historiaNoPublicado    = plantilla("reason not published", "motivo no publicado")

	historiaTareaRevertir     = plantilla("revert", "revertir")
	historiaTareaInjerto      = plantilla("graft", "injerto")
	historiaTareaSubidaGit    = plantilla("upload from git", "subida desde git")
	historiaTareaVerificacion = plantilla("verification", "verificación")
	historiaTareaLotes        = plantilla("batches", "lotes")
	historiaTareaEnLinea      = plantilla("inline", "en línea")
)

// Lo que jighub guarda en español sea cual sea el idioma de quien lo pide.
var (
	historiaRevertir         = plantilla("Revert %s", "Revertir %s")
	historiaLlevar           = plantilla("Backport @%s to %s", "Llevar @%s a %s")
	historiaUnirTarea        = plantilla("Merge proposal #%s", "Unir la propuesta #%s")
	historiaUnirMotivo       = plantilla("Merge %s (proposal #%s by %s)", "Unir %s (propuesta #%s de %s)")
	historiaCopiaPrueba      = plantilla("Test copy %s (proposal #%s, version %s)", "Copia de prueba %s (propuesta #%s, versión %s)")
	historiaPropuestaVersion = plantilla("Proposal #%s, version %s", "Propuesta #%s, versión %s")
	historiaPropuesta        = plantilla("Proposal #%s", "Propuesta #%s")
	historiaSugerenciaTarea  = plantilla("Apply @%s’s suggestion on %s", "Aplicar la sugerencia de @%s en %s")
	historiaSugerenciaMotivo = plantilla("Apply @%s’s suggestion on %s %s (commented on @%s, applied by @%s)%s", "Aplica la sugerencia de @%s en %s %s (comentada en @%s, aplicada por @%s)%s")
	historiaSugerenciasTarea = plantilla("Apply %s suggestions on %s", "Aplicar %s sugerencias en %s")
	historiaSugerencias      = plantilla("Apply %s suggestions on %s %s (commented on @%s, applied by @%s)%s", "Aplica %s sugerencias en %s %s (comentadas en @%s, aplicadas por @%s)%s")
	historiaTraerNuevo       = plantilla("Bring what’s new from the original", "Traer lo nuevo del original")
	historiaMarcarFormato    = plantilla("Mark @%s as a formatting-only change", "Marcar @%s como cambio de solo formato")
	historiaQuitarFormato    = plantilla("Remove @%s from the formatting-only changes", "Quitar @%s de los cambios de solo formato")
	historiaRestaurarCarpeta = plantilla("Restore a folder as it was at %s", "Restaurar una carpeta como estaba en %s")

	// Los motivos que ponen la API y `jh` cuando no se da otro.
	historiaEditar            = plantilla("Edit %s", "Editar %s")
	historiaEliminarCarpeta   = plantilla("Delete the folder %s", "Eliminar la carpeta %s")
	historiaEliminarAlgo      = plantilla("Delete a file or a folder", "Eliminar un archivo o una carpeta")
	historiaCambiarPermiso    = plantilla("Change the execute permission", "Cambiar el permiso de ejecución")
	historiaMoverVarios       = plantilla("Move, duplicate or delete files", "Mover, duplicar o eliminar archivos")
	historiaNotaRevertir      = plantilla("%s asked for it on jighub: reverts %s.", "Lo pidió %s desde jighub: revierte %s.")
	historiaNotaLlevar        = plantilla("%s asked for it on jighub: backports principal@%s to %s.", "Lo pidió %s desde jighub: lleva principal@%s a %s.")
	historiaNotaAplica        = plantilla("Reason given by who applies it (@%s): %s", "Motivo de quien lo aplica (@%s): %s")
	historiaUnionPropuesta    = plantilla("jighub proposal #%s", "Propuesta #%s de jighub")
	historiaUnionAutor        = plantilla("- Original author: %s.", "- Autor original: %s.")
	historiaUnionQuien        = plantilla("- Merged by: @%s.", "- Unido por: @%s.")
	historiaUnionOtro         = plantilla("- It comes from another project.", "- Viene de otro proyecto.")
	historiaUnionSobre        = plantilla("- Made on top of @%s, version %s of the proposal.", "- Hecha sobre @%s, versión %s de la propuesta.")
	historiaUnionCharla       = plantilla("- Conversation and diff: %s", "- Conversación y diff: %s")
	historiaUnionDelegada     = plantilla("Delegated authorship: the author of the land is who proposed; who merged it is recorded as `merged_by`.", "Autoría delegada: el autor del land es quien propuso; quien lo unió consta como `merged_by`.")
	historiaProyectoCarpeta   = plantilla("the folder %s", "la carpeta %s")
	historiaArchivosSugeridos = plantilla("%s files", "%s archivos")
)

// historiaHueco es lo que puede ir en un «%s» de una forma: la expresión que lo reconoce (sin grupos que capturen) y cómo se
// lee en l. Si ver dice que no, la forma entera no vale.
type historiaHueco struct {
	re  string
	ver func(l idioma.Lengua, s string, hondo int) (string, bool)
}

// historiaForma es una frase que genera el programa.
type historiaForma struct {
	texto interface{ En(idioma.Lengua) string }
	// bilingue: se guarda en el idioma de quien escribe. Las demás, solo en español.
	bilingue bool
	huecos   []historiaHueco
	re       map[idioma.Lengua]*regexp.Regexp
}

var historiaVerbo = regexp.MustCompile(`%[sd]`)

func historiaCompilar(formas []*historiaForma) []*historiaForma {
	for _, f := range formas {
		f.re = map[idioma.Lengua]*regexp.Regexp{}
		for _, l := range []idioma.Lengua{idioma.ES, idioma.EN} {
			if l == idioma.EN && !f.bilingue {
				continue
			}
			var b strings.Builder
			b.WriteString("^")
			for i, literal := range historiaVerbo.Split(f.texto.En(l), -1) {
				if i > 0 {
					b.WriteString("(" + f.huecos[i-1].re + ")")
				}
				b.WriteString(regexp.QuoteMeta(literal))
			}
			b.WriteString("$")
			f.re[l] = regexp.MustCompile(b.String())
		}
	}
	return formas
}

// historiaLeer es s en l si es alguna de las formas, guardada en el otro idioma.
func historiaLeer(formas []*historiaForma, l idioma.Lengua, s string, hondo int) (string, bool) {
	if hondo > 4 {
		return s, false
	}
	from := idioma.ES
	if l == idioma.ES {
		from = idioma.EN
	}
next:
	for _, f := range formas {
		re := f.re[from]
		if re == nil {
			continue
		}
		m := re.FindStringSubmatch(s)
		if m == nil {
			continue
		}
		values := make([]string, len(f.huecos))
		for i, h := range f.huecos {
			v, ok := h.ver(l, m[i+1], hondo+1)
			if !ok {
				continue next
			}
			values[i] = v
		}
		i := 0
		return historiaVerbo.ReplaceAllStringFunc(f.texto.En(l), func(string) string {
			i++
			return values[i-1]
		}), true
	}
	return s, false
}

func historiaTalCual(re string) historiaHueco {
	return historiaHueco{re, func(_ idioma.Lengua, s string, _ int) (string, bool) { return s, true }}
}

func historiaEn(l idioma.Lengua) context.Context {
	return idioma.Con(context.Background(), string(l))
}

// historiaCuenta es un hueco «3 archivos»: la cifra con su palabra.
func historiaCuenta(palabra string, plural idioma.Plural) historiaHueco {
	return historiaHueco{`[0-9][0-9.,]* (?:` + palabra + `)`, func(l idioma.Lengua, s string, _ int) (string, bool) {
		cifra, _, _ := strings.Cut(s, " ")
		n, err := strconv.Atoi(strings.NewReplacer(".", "", ",", "").Replace(cifra))
		if err != nil {
			return s, false
		}
		return plural.T(historiaEn(l), n), true
	}}
}

const (
	// Una ruta, aquí, no lleva espacios: con ellos no se distingue de una frase de una persona.
	historiaRutaRE = `\S+`
	// historiaRutaClaraRE es para las frases sin nada más que las distinga de lo que escribe una persona: «Eliminar %s» solo vale
	// con algo que se ve que es una ruta.
	historiaRutaClaraRE = `\S*/\S*|\S*\.[A-Za-z0-9]{1,8}`
)

type historiaTablas struct{ motivos, cola, tareas, notas, union []*historiaForma }

var historiaFormas = sync.OnceValue(func() (t historiaTablas) {
	var (
		n       = historiaTalCual(`[0-9]+`)
		ref     = historiaTalCual(`(?:[^\s@()«»]+)?@[0-9]+`)
		nombre  = historiaTalCual(`[^\s@()]+`)
		quien   = historiaTalCual(`(?:@|[a-z]+:)[^\s()]+`)
		palabra = historiaTalCual(`\S+`)
		marca   = historiaTalCual(`\[jh-[0-9a-f]{12}\]`)
		ruta    = historiaTalCual(historiaRutaRE)
		clara   = historiaTalCual(historiaRutaClaraRE)
		libre   = historiaTalCual(`[^\n]*?`)
		resto   = historiaTalCual(`(?s:.*)`)
		donde   = historiaTalCual(`[^\n]+?:[0-9]+(?:-[0-9]+)?`)
	)
	jig := func(x idioma.Texto, huecos ...historiaHueco) *historiaForma {
		return &historiaForma{texto: x, huecos: huecos}
	}
	dos := func(x interface{ En(idioma.Lengua) string }, huecos ...historiaHueco) *historiaForma {
		return &historiaForma{texto: x, bilingue: true, huecos: huecos}
	}
	// El motivo que va dentro de otro: se lee a su vez, y si no es del programa queda como está.
	dentro := historiaHueco{`(?s:.*?)`, func(l idioma.Lengua, s string, hondo int) (string, bool) {
		out, _ := historiaLeer(t.motivos, l, s, hondo)
		return out, true
	}}
	antes := historiaHueco{`(?s:.*?\n)?`, dentro.ver}
	choques := historiaHueco{`(?s:.*)`, func(l idioma.Lengua, s string, _ int) (string, bool) {
		if l == idioma.EN {
			s = strings.ReplaceAll(s, "» (agente ", "» (agent ")
		}
		return s, true
	}}
	mas := func(es, en string) historiaHueco {
		return historiaHueco{`(?:, ` + es + ` @[^\s,]+)*`, func(l idioma.Lengua, s string, _ int) (string, bool) {
			if l == idioma.EN {
				s = strings.ReplaceAll(s, ", "+es+" ", ", "+en+" ")
			}
			return s, true
		}}
	}
	editores, partes := mas("editada por", "edited by"), mas("con parte de", "with part by")
	variosArchivos := historiaHueco{`[0-9]+ archivos|\S+`, func(l idioma.Lengua, s string, _ int) (string, bool) {
		if cifra, ok := strings.CutSuffix(s, " archivos"); ok && l == idioma.EN {
			return strings.Replace(historiaArchivosSugeridos.En(l), "%s", cifra, 1), true
		}
		return s, true
	}}

	// Lo que jig añade a un motivo: vale también en lo que sigue a su primera línea.
	t.cola = historiaCompilar([]*historiaForma{
		jig(historiaInjertoRango, dentro, historiaTalCual(`(?:[^ ()@]+)?@[0-9]+`), historiaTalCual(`(?:[^ ()@]+)?@?[0-9]+`)),
		jig(historiaInjerto, dentro, historiaTalCual(`(?:[^ ()@]+)?@[0-9]+`)),
		jig(historiaRevierte, dentro, n),
		jig(historiaResolutor, antes, libre, choques),
	})

	carpeta := historiaCompilar([]*historiaForma{dos(historiaProyectoCarpeta, ruta)})
	// en es un nombre de «Eliminar %s»: una ruta o «la carpeta x».
	en := historiaHueco{`(?:la carpeta|the folder) \S+|` + historiaRutaRE, func(l idioma.Lengua, s string, hondo int) (string, bool) {
		out, _ := historiaLeer(carpeta, l, s, hondo)
		return out, true
	}}
	gestion := historiaCompilar([]*historiaForma{
		dos(CodigoEditarEliminarQue, en), dos(CodigoEditarRenombrarA, en, ruta), dos(CodigoEditarMoverA, en, ruta),
		dos(CodigoEditarHacerEjecQue, ruta), dos(CodigoEditarQuitarPermisoA, ruta), dos(CodigoEditarDuplicarEn, en, ruta),
	})

	t.motivos = append(historiaCompilar([]*historiaForma{
		jig(historiaReparado, n, dentro),
		jig(historiaDeGit, libre, palabra, resto),
		jig(historiaRevertido, libre, n, dentro),
		jig(historiaRevertidoCorto, libre, n, dentro),
		jig(historiaImportacion), jig(historiaCreado), jig(historiaSinMotivo), jig(historiaSinMensaje), jig(historiaNoPublicado),

		jig(historiaRevertir, ref),
		jig(historiaLlevar, n, palabra),
		jig(historiaUnirMotivo, marca, n, quien),
		jig(historiaCopiaPrueba, marca, n, n),
		jig(historiaPropuesta, n),
		jig(historiaSugerenciaMotivo, nombre, donde, marca, n, nombre, editores),
		jig(historiaSugerencias, n, variosArchivos, marca, n, nombre, partes),
		jig(historiaMarcarFormato, n),
		jig(historiaQuitarFormato, n),
		jig(historiaRestaurarCarpeta, ref),
		dos(OrgBMotivoRestaurarArchivo, ref),
		dos(OrgBMotivoRestaurar, ruta, ref),
		dos(CodigoEditarDeshacerEn, ruta, ref),
		dos(CodigoEditarTraerDe, palabra, ref, ruta),
		dos(ProyectoBaseBReemplazarPor, libre, libre),
		dos(ProyectoBaseBQuitar, libre),

		jig(historiaEliminarAlgo), jig(historiaCambiarPermiso), jig(historiaMoverVarios),
		jig(historiaEliminarCarpeta, clara),
		{texto: CodigoEditarEliminarQue, huecos: []historiaHueco{clara}},
		{texto: CodigoEditarRenombrarA, huecos: []historiaHueco{clara, clara}},
		{texto: CodigoEditarMoverA, huecos: []historiaHueco{clara, clara}},
		{texto: CodigoEditarDuplicarEn, huecos: []historiaHueco{clara, clara}},
		{texto: CodigoEditarHacerEjecQue, huecos: []historiaHueco{clara}},
		{texto: CodigoEditarQuitarPermisoA, huecos: []historiaHueco{clara}},
		jig(historiaEditar, clara),
	}), t.cola...)

	archivos := historiaCuenta(`archivos?|files?`, CodigoEditarArchivos)
	t.tareas = historiaCompilar([]*historiaForma{
		jig(historiaTareaRevertir), jig(historiaTareaInjerto), jig(historiaTareaSubidaGit), jig(historiaTareaVerificacion),
		jig(historiaTareaLotes), jig(historiaTareaEnLinea),
		jig(historiaUnirTarea, n),
		jig(historiaPropuestaVersion, n, n),
		jig(historiaSugerenciaTarea, nombre, donde),
		jig(historiaSugerenciasTarea, n, variosArchivos),
		jig(historiaTraerNuevo),
		dos(CodigoEditarTareaGestion, historiaHueco{`[^\n]+`, func(l idioma.Lengua, s string, hondo int) (string, bool) {
			return historiaLeer(gestion, l, s, hondo)
		}}),
		dos(CodigoEditarTareaCrear, ruta),
		dos(CodigoEditarTareaRenombrar, ruta, ruta),
		dos(CodigoEditarTareaEditar, ruta),
		dos(CodigoEditarTareaRestaurar, ruta),
		dos(CodigoEditarTareaVarios, archivos),
		dos(CodigoEditarTareaSubir, archivos),
		dos(CodigoEditarTareaParche), dos(CodigoEditarTareaReemplazar), dos(CodigoEditarTareaReemplazoOrg), dos(CodigoEditarTareaFormato),
		dos(CodigoEditarTareaPorAPIUno),
		dos(CodigoEditarTareaPorAPIVarios, n),
	})

	// El último párrafo de las notas de lo que se escribe desde la web o la API.
	t.notas = historiaCompilar([]*historiaForma{
		jig(historiaNotaRevertir, palabra, ref),
		jig(historiaNotaLlevar, palabra, n, palabra),
		dos(CodigoEditarNotaEditor), dos(CodigoEditarNotaRestaurado), dos(CodigoEditarNotaTomadoDe, ref), dos(CodigoEditarNotaParche),
		dos(CodigoEditarNotaReemplazar, historiaCuenta(`coincidencias?|match(?:es)?`, CodigoEditarCoincidencias), n),
		dos(CodigoEditarNotaReemplazoOrg), dos(CodigoEditarNotaFormato), dos(CodigoEditarNotaPorAPI),
		dos(ProyectoBaseBReemplazarNota, n, n, n),
	})

	t.union = historiaCompilar([]*historiaForma{
		jig(historiaUnionPropuesta, n), jig(historiaUnionAutor, palabra), jig(historiaUnionQuien, nombre), jig(historiaUnionOtro),
		jig(historiaUnionSobre, n, n), jig(historiaUnionCharla, palabra), jig(historiaUnionDelegada),
	})
	return t
})

// MotivoGuardado es el motivo de un cambio (o su primera línea) en el idioma de ctx.
func MotivoGuardado(ctx context.Context, motive string) string {
	out, _ := historiaLeer(historiaFormas().motivos, idioma.Actual(ctx), motive, 0)
	return out
}

// CuerpoGuardado es lo que sigue a la primera línea de un motivo: ahí solo se lee lo que jig añade al final.
func CuerpoGuardado(ctx context.Context, body string) string {
	out, _ := historiaLeer(historiaFormas().cola, idioma.Actual(ctx), body, 0)
	return out
}

// TareaGuardada es la tarea de un cambio en el idioma de ctx. Sin tarea propia, jighub pone el motivo de tarea.
func TareaGuardada(ctx context.Context, task string) string {
	t, l := historiaFormas(), idioma.Actual(ctx)
	if out, ok := historiaLeer(t.tareas, l, task, 0); ok {
		return out
	}
	out, _ := historiaLeer(t.motivos, l, task, 0)
	return out
}

// NotasGuardadas es las notas de un cambio en el idioma de ctx: lo que jighub escribe entero o añade detrás de lo de la persona.
func NotasGuardadas(ctx context.Context, notes string) string {
	t, l := historiaFormas(), idioma.Actual(ctx)
	if l == idioma.EN && strings.HasPrefix(notes, "Motivo de quien lo aplica (@") {
		return historiaNotaDeQuienAplica(notes)
	}
	lines := strings.Split(strings.TrimRight(notes, "\n"), "\n")
	_, first := historiaLeer(t.union[:1], l, lines[0], 0)
	if _, last := historiaLeer(t.union[len(t.union)-1:], l, lines[len(lines)-1], 0); first && last {
		for i := range lines {
			lines[i], _ = historiaLeer(t.union, l, lines[i], 0)
		}
		return strings.Join(lines, "\n")
	}
	// Del final hacia atrás: puede haber más de un párrafo de jighub seguido.
	paragraphs := strings.Split(notes, "\n\n")
	for i := len(paragraphs) - 1; i >= 0; i-- {
		out, ok := historiaLeer(t.notas, l, paragraphs[i], 0)
		if !ok {
			break
		}
		paragraphs[i] = out
	}
	return strings.Join(paragraphs, "\n\n")
}

var historiaAplicaRE = regexp.MustCompile(`(?s)^Motivo de quien lo aplica \(@([^\s()]+)\): (.*)$`)

func historiaNotaDeQuienAplica(notes string) string {
	m := historiaAplicaRE.FindStringSubmatch(notes)
	if m == nil {
		return notes
	}
	i := 0
	return historiaVerbo.ReplaceAllStringFunc(historiaNotaAplica.En(idioma.EN), func(string) string {
		i++
		return m[i]
	})
}
