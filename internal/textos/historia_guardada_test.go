package textos

import (
	"context"
	"testing"

	"jighub/internal/idioma"
)

func TestHistoriaGuardada(t *testing.T) {
	en, es := idioma.Con(context.Background(), "en"), idioma.Con(context.Background(), "es")
	prueba := func(que string, leer func(context.Context, string) string, ctx context.Context, casos map[string]string) {
		for stored, want := range casos {
			if got := leer(ctx, stored); got != want {
				t.Errorf("%s %q: %q, se esperaba %q", que, stored, got, want)
			}
		}
	}
	prueba("motivo", MotivoGuardado, en, map[string]string{
		"importación inicial":                                "initial import",
		"Revertir @12":                                       "Revert @12",
		"Revertir v1@3":                                      "Revert v1@3",
		"grupo de pagos (revierte @4)":                       "grupo de pagos (reverts @4)",
		"importación inicial (injerto de principal@5)":       "initial import (graft of principal@5)",
		"revertido: TestX (@7: subir precios (revierte @3))": "reverted: TestX (@7: subir precios (reverts @3))",
		"reparado tras la reversión @8: importación inicial": "repaired after revert @8: initial import",
		"Restaurar a.go como estaba en @3":                   "Restore a.go as it was at @3",
		"Reemplazar «uno» por «dos»":                         "Replace “uno” with “dos”",
		"Eliminar src/viejo.go":                              "Delete src/viejo.go",
		"Unir [jh-0123456789ab] (propuesta #5 de @ana)":      "Merge [jh-0123456789ab] (proposal #5 by @ana)",
		"Aplica 2 sugerencias en 3 archivos [jh-0123456789ab] (comentadas en @7, aplicadas por @beto), con parte de @eva": "Apply 2 suggestions on 3 files [jh-0123456789ab] (commented on @7, applied by @beto), with part by @eva",
		// De una persona: una palabra o media frase del programa no bastan.
		"Revertir el menú porque sí":                "Revertir el menú porque sí",
		"Revertir @12 y arreglar":                   "Revertir @12 y arreglar",
		"Eliminar código muerto":                    "Eliminar código muerto",
		"Editar los textos":                         "Editar los textos",
		"Restaurar el menú como estaba en la demo":  "Restaurar el menú como estaba en la demo",
		"la importación inicial fallaba":            "la importación inicial fallaba",
		"se revierte @4 a mano (revierte @4) luego": "se revierte @4 a mano (revierte @4) luego",
	})
	prueba("motivo en español", MotivoGuardado, es, map[string]string{
		"importación inicial":          "importación inicial",
		"Restore a.go as it was at @3": "Restaurar a.go como estaba en @3",
	})
	prueba("cuerpo", CuerpoGuardado, en, map[string]string{
		"segunda línea (revierte @3)": "segunda línea (reverts @3)",
		"Revertir @12":                "Revertir @12",
		"[resuelto por el resolutor (ia): choque en a.go con @3.]":        "[resolved by the resolver (ia): clash in a.go con @3.]",
		"más\n[resuelto por el resolutor (ia): choque en a.go con @3.]":   "más\n[resolved by the resolver (ia): clash in a.go con @3.]",
		"una nota que dice importación inicial y sigue con lo de siempre": "una nota que dice importación inicial y sigue con lo de siempre",
	})
	prueba("tarea", TareaGuardada, en, map[string]string{
		"revertir":                                 "revert",
		"Revertir @12":                             "Revert @12",
		"Llevar @4 a v1":                           "Backport @4 to v1",
		"Editar a.go desde la web":                 "Edit a.go from the web",
		"Subir 3 archivos desde la web":            "Upload 3 files from the web",
		"Eliminar la carpeta docs desde la web":    "Delete the folder docs from the web",
		"Escribir 4 archivos por la API":           "Write 4 files through the API",
		"Propuesta #2, versión 3":                  "Proposal #2, version 3",
		"Arreglar el formulario desde la web":      "Arreglar el formulario desde la web",
		"Crear el formulario de alta desde la web": "Crear el formulario de alta desde la web",
		"revertir lo de ayer":                      "revertir lo de ayer",
	})
	prueba("tarea en español", TareaGuardada, es, map[string]string{"Edit a.go from the web": "Editar a.go desde la web"})
	prueba("notas", NotasGuardadas, en, map[string]string{
		"Lo pidió ana desde jighub: revierte @2.":                                                                                                        "ana asked for it on jighub: reverts @2.",
		"mi nota: Hecho por la API de jighub. No.\n\nHecho desde el editor web de jighub.":                                                               "mi nota: Hecho por la API de jighub. No.\n\nMade with jighub’s web editor.",
		"x\n\nBuscar y reemplazar: 2 coincidencias en 1 archivos, calculado sobre @3.\n\nHecho por la API de jighub.":                                    "x\n\nFind and replace: 2 matches in 1 files, computed on @3.\n\nDone through jighub’s API.",
		"Motivo de quien lo aplica (@ana): porque sí":                                                                                                    "Reason given by who applies it (@ana): porque sí",
		"Propuesta #3 de jighub\n\n- Unido por: @ana.\n\nAutoría delegada: el autor del land es quien propuso; quien lo unió consta como `merged_by`.\n": "jighub proposal #3\n\n- Merged by: @ana.\n\nDelegated authorship: the author of the land is who proposed; who merged it is recorded as `merged_by`.",
		"- Unido por: @ana.": "- Unido por: @ana.",
	})
}
