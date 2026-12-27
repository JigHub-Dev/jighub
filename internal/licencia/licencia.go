// Package licencia reconoce la licencia de un proyecto por el texto de su archivo LICENSE.
//
// Compara el texto, ya normalizado, contra los textos de referencia de SPDX que lleva embebidos (carpeta textos/) con la
// similitud de Dice sobre conjuntos de 4-gramas de palabras. La normalización quita lo que cambia de un proyecto a otro sin
// cambiar la licencia: mayúsculas, signos, saltos de línea, numeración de cláusulas y la línea de copyright (año y titular).
// No es una opinión jurídica: dice a qué texto se parece el archivo y cuánto.
package licencia

import (
	"context"
	"embed"
	"hash/fnv"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"

	"jighub/internal/idioma"
	catalogo "jighub/internal/textos"
)

//go:embed textos/*.txt
var plantillas embed.FS

// Nivel es qué tan seguro es el parecido.
type Nivel string

const (
	// Exacta: el texto es el de la licencia (similitud ≥ 0,9), salvo año y titular.
	Exacta Nivel = "exacta"
	// Parecida: se parece a una licencia conocida (entre 0,7 y 0,9) pero tiene cambios.
	Parecida Nivel = "parecida"
	// Personalizada: no se parece lo bastante a ninguna de las conocidas.
	Personalizada Nivel = "personalizada"
	// Vacia: el archivo no tiene texto.
	Vacia Nivel = "vacia"
)

const (
	umbralExacta   = 0.9
	umbralParecida = 0.7
	// ventana es el largo, en palabras, de cada n-grama.
	ventana = 4
	// maxBytes es lo que se lee de un archivo de licencia; las licencias reales pesan menos de 40 KiB.
	maxBytes = 256 << 10
)

// Resultado es lo que se detectó en un archivo de licencia.
type Resultado struct {
	SPDX      string  // identificador de la licencia más cercana ("MIT"); vacío si el archivo está vacío
	Nombre    string  // nombre completo de esa licencia
	Similitud float64 // de 0 a 1
	Nivel     Nivel
}

// Etiqueta es el texto corto que se muestra en el chip: «MIT», «parecida a MIT» o «personalizada».
func (r Resultado) Etiqueta() string {
	switch r.Nivel {
	case Exacta:
		return r.SPDX
	case Parecida:
		return "parecida a " + r.SPDX
	case Personalizada:
		return "personalizada"
	}
	return ""
}

// referencia es una licencia conocida con su conjunto de n-gramas.
type referencia struct {
	spdx   string
	nombre string
	gramas map[uint64]struct{}
}

// traducidos son los nombres que no se dicen igual en los dos idiomas.
var traducidos = []idioma.Texto{catalogo.ProyectoBaseBLicenciaMIT, catalogo.ProyectoBaseBLicenciaBSD3, catalogo.ProyectoBaseBLicenciaBSD2,
	catalogo.ProyectoBaseBLicenciaISC, catalogo.ProyectoBaseBLicenciaBSD0}

// Traducido dice en el idioma de ctx un nombre dado por Nombre; los demás salen igual.
func Traducido(ctx context.Context, nombre string) string {
	for _, t := range traducidos {
		if nombre == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	return nombre
}

// nombres lista las licencias reconocidas, en el orden en que desempatan: la primera gana si dos empatan.
var nombres = []struct{ spdx, nombre string }{
	{"MIT", catalogo.ProyectoBaseBLicenciaMIT.En(idioma.ES)},
	{"Apache-2.0", "Apache License 2.0"},
	{"BSD-3-Clause", catalogo.ProyectoBaseBLicenciaBSD3.En(idioma.ES)},
	{"BSD-2-Clause", catalogo.ProyectoBaseBLicenciaBSD2.En(idioma.ES)},
	{"ISC", catalogo.ProyectoBaseBLicenciaISC.En(idioma.ES)},
	{"0BSD", catalogo.ProyectoBaseBLicenciaBSD0.En(idioma.ES)},
	{"GPL-3.0", "GNU GPL 3.0"},
	{"GPL-2.0", "GNU GPL 2.0"},
	{"LGPL-3.0", "GNU LGPL 3.0"},
	{"AGPL-3.0", "GNU AGPL 3.0"},
	{"MPL-2.0", "Mozilla Public License 2.0"},
	{"Unlicense", "The Unlicense"},
	{"CC0-1.0", "Creative Commons Zero 1.0"},
	{"BSL-1.0", "Boost Software License 1.0"},
}

var (
	cargar sync.Once
	todas  []referencia
)

func referencias() []referencia {
	cargar.Do(func() {
		for _, n := range nombres {
			b, err := plantillas.ReadFile("textos/" + n.spdx + ".txt")
			if err != nil {
				panic("licencia: falta el texto de " + n.spdx + ": " + err.Error())
			}
			todas = append(todas, referencia{spdx: n.spdx, nombre: n.nombre, gramas: gramas(palabras(string(b)))})
		}
	})
	return todas
}

// Nombre devuelve el nombre completo de una licencia por su identificador SPDX, o el mismo identificador si no se conoce.
func Nombre(spdx string) string {
	for _, n := range nombres {
		if n.spdx == spdx {
			return n.nombre
		}
	}
	return spdx
}

// Detectar compara el texto de un archivo de licencia con las conocidas.
func Detectar(texto []byte) Resultado {
	if len(texto) > maxBytes {
		texto = texto[:maxBytes]
	}
	pals := palabras(string(texto))
	if len(pals) == 0 {
		return Resultado{Nivel: Vacia}
	}
	g := gramas(pals)
	var mejor Resultado
	for _, ref := range referencias() {
		if s := dice(g, ref.gramas); s > mejor.Similitud {
			mejor = Resultado{SPDX: ref.spdx, Nombre: ref.nombre, Similitud: s}
		}
	}
	switch {
	case mejor.Similitud >= umbralExacta:
		mejor.Nivel = Exacta
	case mejor.Similitud >= umbralParecida:
		mejor.Nivel = Parecida
	default:
		mejor.Nivel = Personalizada
		mejor.SPDX, mejor.Nombre = "", ""
	}
	return mejor
}

// dice es 2·|A∩B| / (|A|+|B|): 1 si los conjuntos son iguales, 0 si no comparten nada.
func dice(a, b map[uint64]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	comun := 0
	for k := range a {
		if _, ok := b[k]; ok {
			comun++
		}
	}
	return 2 * float64(comun) / float64(len(a)+len(b))
}

func gramas(pals []string) map[uint64]struct{} {
	out := make(map[uint64]struct{}, len(pals))
	h := fnv.New64a()
	for i := 0; i+ventana <= len(pals); i++ {
		h.Reset()
		for _, p := range pals[i : i+ventana] {
			_, _ = h.Write([]byte(p))
			_, _ = h.Write([]byte{0})
		}
		out[h.Sum64()] = struct{}{}
	}
	return out
}

var (
	// líneas de copyright con año o marcador: «Copyright (c) 2024 Acme», «© 2024», «Copyright (C) <year> <name of author>».
	reCopyright = regexp.MustCompile(`^(?:copyright|\(c\)|©)\s*(?:\(c\)|©)?\s*(?:\d{4}|<|\[|by\s|\(c\)|©)`)
	// marcador de lista al principio de una línea: «1.», «2)», «(a)», «b.».
	reMarcador = regexp.MustCompile(`^(?:\(?\d{1,2}[.)]|\([a-z0-9]{1,3}\)|[a-z][.)])\s+`)
	rePalabra  = regexp.MustCompile(`[\p{L}\p{N}]+`)
)

// palabras normaliza el texto de una licencia y lo parte en palabras en minúscula, sin signos.
func palabras(texto string) []string {
	var buf strings.Builder
	for _, l := range strings.Split(texto, "\n") {
		l = strings.ToLower(strings.TrimSpace(l))
		l = strings.TrimLeft(l, "#*_>- \t")
		if reCopyright.MatchString(l) {
			continue // año y titular: cambian en cada proyecto
		}
		l = reMarcador.ReplaceAllString(l, "")
		buf.WriteString(l)
		buf.WriteByte('\n')
	}
	return rePalabra.FindAllString(buf.String(), -1)
}

// nombresDeLicencia son los nombres base, en minúscula y sin extensión, de los archivos de licencia que se buscan en la raíz.
// El orden es el de preferencia.
var nombresDeLicencia = []string{"license", "licence", "copying", "unlicense"}

var extensionesDeLicencia = map[string]bool{"": true, ".md": true, ".txt": true}

// EsArchivoDeLicencia dice si un nombre de la raíz es un archivo de licencia: LICENSE, LICENSE.md, LICENSE.txt, COPYING,
// UNLICENSE, LICENCE (con cualquier combinación de mayúsculas).
func EsArchivoDeLicencia(nombre string) bool {
	return rangoDeLicencia(nombre) >= 0
}

func rangoDeLicencia(nombre string) int {
	l := strings.ToLower(nombre)
	ext := path.Ext(l)
	if !extensionesDeLicencia[ext] {
		return -1
	}
	base := strings.TrimSuffix(l, ext)
	for i, n := range nombresDeLicencia {
		if base == n {
			return i*3 + extRango(ext)
		}
	}
	return -1
}

func extRango(ext string) int {
	switch ext {
	case "":
		return 0
	case ".md":
		return 1
	}
	return 2
}

// ElegirArchivo escoge el archivo de licencia entre los nombres de la raíz: LICENSE antes que LICENCE, COPYING y UNLICENSE; y,
// de cada uno, sin extensión antes que .md y .txt. Devuelve false si no hay ninguno.
func ElegirArchivo(entradas []string) (string, bool) {
	var cand []string
	for _, n := range entradas {
		if rangoDeLicencia(n) >= 0 {
			cand = append(cand, n)
		}
	}
	if len(cand) == 0 {
		return "", false
	}
	sort.SliceStable(cand, func(i, j int) bool {
		ri, rj := rangoDeLicencia(cand[i]), rangoDeLicencia(cand[j])
		if ri != rj {
			return ri < rj
		}
		return cand[i] < cand[j]
	})
	return cand[0], true
}
