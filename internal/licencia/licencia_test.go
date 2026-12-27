package licencia

import (
	"regexp"
	"strings"
	"testing"
)

func texto(t *testing.T, spdx string) string {
	t.Helper()
	b, err := plantillas.ReadFile("textos/" + spdx + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// cadaLicencia corre f con el texto de referencia de cada licencia reconocida.
func cadaLicencia(t *testing.T, f func(t *testing.T, spdx, txt string)) {
	t.Helper()
	for _, n := range nombres {
		t.Run(n.spdx, func(t *testing.T) { f(t, n.spdx, texto(t, n.spdx)) })
	}
}

func esperar(t *testing.T, got Resultado, spdx string, nivel Nivel) {
	t.Helper()
	if got.SPDX != spdx || got.Nivel != nivel {
		t.Fatalf("se detectó %q (%s, %.3f); se esperaba %q (%s)", got.SPDX, got.Nivel, got.Similitud, spdx, nivel)
	}
}

func TestReferenciasSeReconocenEntreSi(t *testing.T) {
	cadaLicencia(t, func(t *testing.T, spdx, txt string) {
		r := Detectar([]byte(txt))
		esperar(t, r, spdx, Exacta)
		if r.Similitud < 0.99 {
			t.Errorf("el texto de referencia debería ser casi idéntico a sí mismo, da %.3f", r.Similitud)
		}
	})
}

// Licencias hermanas (BSD-2 y BSD-3, GPL-3.0 y AGPL-3.0) se parecen hasta 0,91 entre sí: cada texto debe quedarse con una ventaja
// clara sobre su hermana, y nunca llegar a parecerse del todo.
func TestReferenciasNoSeConfunden(t *testing.T) {
	refs := referencias()
	for i, a := range refs {
		for _, b := range refs[i+1:] {
			if s := dice(a.gramas, b.gramas); s >= 0.92 {
				t.Errorf("%s y %s se parecen %.3f", a.spdx, b.spdx, s)
			}
		}
	}
}

func TestOtroTitularYAnio(t *testing.T) {
	re := regexp.MustCompile(`(?m)^.*(?:<year>|<copyright holders>|<owner>|<copyright notice>).*$`)
	for _, spdx := range []string{"MIT", "BSD-2-Clause", "BSD-3-Clause", "ISC"} {
		t.Run(spdx, func(t *testing.T) {
			txt := texto(t, spdx)
			for _, linea := range []string{
				"Copyright (c) 2026 Ana María Ruiz y Compañía, S.L.",
				"Copyright 2019-2026 The Foo Authors",
				"Copyright © 2024 Acme Corp. All rights reserved.",
				"(c) 2025 Beta\nCopyright (c) 2026 Gamma",
			} {
				got := re.ReplaceAllString(txt, linea)
				if got == txt && spdx != "ISC" {
					// BSD-2 y BSD-3 sí traen su marcador; ISC lo trae como «<copyright notice>»
					t.Fatalf("la prueba no sustituyó la línea de copyright en %s", spdx)
				}
				esperar(t, Detectar([]byte(got)), spdx, Exacta)
			}
		})
	}
}

func TestOtroSaltoDeLinea(t *testing.T) {
	cadaLicencia(t, func(t *testing.T, spdx, txt string) {
		// reflujo a 64 columnas, conservando los párrafos
		var out []string
		for _, par := range strings.Split(strings.ReplaceAll(txt, "\r\n", "\n"), "\n\n") {
			var linea strings.Builder
			for _, p := range strings.Fields(par) {
				if linea.Len()+len(p) > 64 {
					out = append(out, linea.String())
					linea.Reset()
				}
				if linea.Len() > 0 {
					linea.WriteByte(' ')
				}
				linea.WriteString(p)
			}
			out = append(out, linea.String(), "")
		}
		esperar(t, Detectar([]byte(strings.Join(out, "\r\n"))), spdx, Exacta)
		// y cada párrafo en una sola línea, todo en mayúsculas
		var pars []string
		for _, par := range strings.Split(txt, "\n\n") {
			pars = append(pars, strings.Join(strings.Fields(par), " "))
		}
		esperar(t, Detectar([]byte(strings.ToUpper(strings.Join(pars, "\n\n")))), spdx, Exacta)
	})
}

func TestCabeceraYPieExtra(t *testing.T) {
	cadaLicencia(t, func(t *testing.T, spdx, txt string) {
		cab := "Proyecto Foo\nhttps://foo.example\n\nEste proyecto se distribuye bajo la licencia que sigue.\n\n"
		pie := "\n\nPara dudas escribe a legal@foo.example\n"
		esperar(t, Detectar([]byte(cab+txt+pie)), spdx, Exacta)
	})
}

func TestMarkdownYNumeracion(t *testing.T) {
	txt := texto(t, "BSD-3-Clause")
	md := "# Licencia\n\n> " + strings.ReplaceAll(txt, "\n", "\n> ")
	esperar(t, Detectar([]byte(md)), "BSD-3-Clause", Exacta)
	// la numeración cambia de «1.» a «(1)», «a)» o desaparece
	for _, rep := range []string{"(1)", "1)", "a)", "-"} {
		v := regexp.MustCompile(`(?m)^[123]\.`).ReplaceAllString(txt, rep)
		esperar(t, Detectar([]byte(v)), "BSD-3-Clause", Exacta)
	}
	gpl := texto(t, "GPL-3.0")
	v := regexp.MustCompile(`(?m)^(\s*)(\d{1,2})\. `).ReplaceAllString(gpl, "$1($2) ")
	esperar(t, Detectar([]byte(v)), "GPL-3.0", Exacta)
}

func TestParecidaYPersonalizada(t *testing.T) {
	// MIT sin la limitación de responsabilidad: sigue siendo reconocible, pero ya no es la licencia.
	mit := texto(t, "MIT")
	i := strings.Index(mit, "IN NO EVENT SHALL")
	if i < 0 {
		t.Fatal("el texto de MIT cambió")
	}
	r := Detectar([]byte(mit[:i]))
	if r.Nivel != Parecida || r.SPDX != "MIT" {
		t.Errorf("MIT recortada: %s a %q (%.3f); se esperaba «parecida» a MIT", r.Nivel, r.SPDX, r.Similitud)
	}
	if r.Etiqueta() != "parecida a MIT" {
		t.Errorf("etiqueta = %q", r.Etiqueta())
	}
	// MIT con una cláusula comercial añadida
	extra := strings.Replace(mit, "The above copyright notice", "The Software may not be used for commercial purposes without a written agreement with the authors, and any use in a competing product requires prior approval. The above copyright notice", 1)
	if r := Detectar([]byte(extra)); r.SPDX != "MIT" || r.Nivel == Personalizada {
		t.Errorf("MIT con cláusula añadida: %s a %q (%.3f)", r.Nivel, r.SPDX, r.Similitud)
	}
	// un texto propio no se parece a nada
	prop := "Todos los derechos reservados. Queda prohibida la copia, distribución o modificación de este software sin permiso escrito de la empresa titular. El uso interno está permitido para empleados."
	r = Detectar([]byte(prop))
	if r.Nivel != Personalizada || r.SPDX != "" || r.Etiqueta() != "personalizada" {
		t.Errorf("texto propio: %+v", r)
	}
	if Detectar([]byte(" \n\t\n")).Nivel != Vacia {
		t.Error("un archivo en blanco debería dar «vacia»")
	}
}

func TestPaginaDeLicenciaDeGPLNoEsAGPL(t *testing.T) {
	// los textos de GPL-3.0, LGPL-3.0 y AGPL-3.0 comparten mucho; cada uno debe quedarse con el suyo
	for _, spdx := range []string{"GPL-3.0", "LGPL-3.0", "AGPL-3.0", "GPL-2.0"} {
		txt := texto(t, spdx)
		esperar(t, Detectar([]byte("Copyright (c) 2026 Foo\n\n"+txt)), spdx, Exacta)
	}
}

func TestArchivoDeLicencia(t *testing.T) {
	for _, n := range []string{"LICENSE", "LICENSE.md", "LICENSE.txt", "COPYING", "UNLICENSE", "LICENCE", "license", "Licence.TXT", "COPYING.md", "unlicense.txt"} {
		if !EsArchivoDeLicencia(n) {
			t.Errorf("%q debería ser archivo de licencia", n)
		}
	}
	for _, n := range []string{"LICENSE.go", "LICENSES", "license_test.go", "NOTICE", "README.md", "LICENSE-MIT", "LICENSE.d", "COPYING.LESSER"} {
		if EsArchivoDeLicencia(n) {
			t.Errorf("%q no debería ser archivo de licencia", n)
		}
	}
	got, ok := ElegirArchivo([]string{"README.md", "COPYING", "LICENSE.md", "LICENSE.txt", "main.go"})
	if !ok || got != "LICENSE.md" {
		t.Errorf("ElegirArchivo = %q, %v", got, ok)
	}
	if got, ok := ElegirArchivo([]string{"UNLICENSE", "COPYING.txt"}); !ok || got != "COPYING.txt" {
		t.Errorf("ElegirArchivo = %q, %v", got, ok)
	}
	if _, ok := ElegirArchivo([]string{"README.md"}); ok {
		t.Error("sin archivo de licencia debería dar false")
	}
}

func TestNombre(t *testing.T) {
	if Nombre("MIT") != "Licencia MIT" || Nombre("Desconocida") != "Desconocida" {
		t.Error("Nombre")
	}
}
