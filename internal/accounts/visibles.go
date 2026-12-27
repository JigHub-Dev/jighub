package accounts

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Los nombres cortos (cuentas, organizaciones, proyectos y equipos) solo admiten ASCII; los visibles, cualquier alfabeto, y ahí
// es donde una «а» cirílica se hace pasar por una «a» (D56, UTS #39). Solo se rechaza lo que escribe una persona. Lo que llega
// del directorio (SCIM) o del acceso de empresa se acepta tal cual, para no atascar altas ni bajas, y lo ya creado no se toca:
// Dubious lo señala.

// Escrituras con letras que pasan por las de otra. Las demás (japonés, chino, árabe…) no imitan a las latinas.
var lookalikeScripts = []string{"Latin", "Cyrillic", "Greek", "Armenian", "Cherokee", "Coptic", "Lisu", "Deseret", "Osage"}

func scriptOf(r rune) string {
	for _, name := range lookalikeScripts {
		if unicode.Is(unicode.Scripts[name], r) {
			return name
		}
	}
	return ""
}

// narrowSpace es un espacio que casi no se ve: no parte la palabra.
func narrowSpace(r rune) bool {
	return r != ' ' && r != '\u00a0' && r != '\u3000' && unicode.Is(unicode.Zs, r)
}

func wordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || r == '\u200c' || r == '\u200d' || narrowSpace(r)
}

// otherWriting es una letra de una escritura que no imita (árabe, hebreo, chino…). Las comunes, como «𝐣», no cuentan.
func otherWriting(r rune) bool {
	return unicode.IsLetter(r) && scriptOf(r) == "" && !unicode.Is(unicode.Common, r)
}

// withoutOtherWritings quita las palabras que llevan alguna de esas letras, enteras: algunas sueltas también se parecen a
// latinas («ا» a «l», «ס» a «o») y un nombre corriente no puede pasar por otro por ellas.
func withoutOtherWritings(name string) string {
	var out, word strings.Builder
	for _, r := range name + " " {
		if wordRune(r) {
			word.WriteRune(r)
			continue
		}
		if !strings.ContainsFunc(word.String(), otherWriting) {
			out.WriteString(word.String())
		}
		word.Reset()
		out.WriteRune(r)
	}
	return strings.TrimSuffix(out.String(), " ")
}

// mixed dice si alguna palabra de name mezcla dos de esas escrituras. Una palabra compuesta de dos tramos de al menos dos
// letras («ITшник») no es un disfraz; si aun así se lee como otro nombre, lo ve asciiReading.
func mixed(name string) bool {
	script, runs, shortest, length := "", 0, 1<<20, 0
	for _, r := range name + " " {
		if narrowSpace(r) {
			continue
		}
		if wordRune(r) {
			switch s := scriptOf(r); {
			case s == "" || unicode.IsMark(r):
			case s == script:
				length++
			default:
				if runs > 0 {
					shortest = min(shortest, length)
				}
				script, runs, length = s, runs+1, 1
			}
			continue
		}
		if runs > 2 || runs == 2 && min(shortest, length) < 2 {
			return true
		}
		script, runs, shortest, length = "", 0, 1<<20, 0
	}
	return false
}

// Imitation dice, para enseñarlo, por qué un nombre puede pasar por otro: lleva caracteres que no se ven, mezcla alfabetos en
// una palabra o, escrito con otro alfabeto, se lee como un nombre reservado. Vacío si no.
func Imitation(name string) string {
	if why, ok := imitation(name); ok {
		return why.En(idioma.ES)
	}
	return ""
}

// imitation es Imitation con la razón en los dos idiomas.
func imitation(name string) (idioma.Texto, bool) {
	if _, hidden := md.CopyableText(name); hidden {
		return textos.ComunidadGenteNombreInvisibles, true
	}
	if mixed(name) {
		return textos.ComunidadGenteNombreMezcla, true
	}
	// Con y sin los signos que parecen letras: «⍺dmin» los usa de letra y «аpi ×», de adorno.
	for _, signs := range []bool{false, true} {
		if reading, _, ok := asciiReading(name, signs); ok && skeletons[Skeleton(reading)] {
			return textos.ComunidadGenteNombreReservado, true
		}
	}
	return idioma.Texto{}, false
}

// asciiReading es cómo se lee en ASCII un nombre escrito, entero o en parte, con caracteres que se les parecen: cuentan las
// letras y las cifras, no los emojis, los espacios, las tildes, las palabras de escrituras que no imitan («中») ni, salvo con
// signs, los signos. foreign: alguna de esas letras es de otro alfabeto. ok es falso si no hay ninguno de esos parecidos o si
// alguna letra latina, cirílica, griega… no se parece a nada de ASCII.
func asciiReading(name string, signs bool) (reading string, foreign, ok bool) {
	name, _ = md.CopyableText(name) // lo invisible no diferencia un nombre de otro
	name = withoutOtherWritings(name)
	var b strings.Builder
	read := func(r rune) bool {
		letter := unicode.IsLetter(r) || unicode.IsDigit(r)
		switch like, found := asciiLookalikes[r]; {
		case r < 0x80:
			if letter || r == '-' {
				b.WriteRune(r)
			}
		case found && (letter || signs):
			b.WriteString(like)
			ok, foreign = true, foreign || unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r)
		case !found && letter:
			return false
		}
		return true
	}
	for _, r := range name {
		switch r {
		case 'ª', 'º': // abreviaturas corrientes («Mª José»), no letras de adorno
			b.WriteByte(map[rune]byte{'ª': 'a', 'º': 'o'}[r])
			continue
		}
		if _, found := asciiLookalikes[r]; found || r < 0x80 || !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			read(r)
			continue
		}
		plain := norm.NFKD.String(string(r))
		if plain != norm.NFD.String(string(r)) { // letras anchas o de adorno
			ok, foreign = true, true
		}
		for _, p := range plain {
			if !read(p) {
				return "", false, false
			}
		}
	}
	return b.String(), foreign, ok
}

// Dubious dice, para señalarlo en las fichas, por qué un nombre que ya está puede pasar por otro: lo de Imitation o estar
// escrito con letras de otro alfabeto que se leen enteras como latinas. Vacío si no.
func Dubious(name string) string {
	if why := Imitation(name); why != "" {
		return why
	}
	if _, foreign, ok := asciiReading(name, false); ok && foreign {
		return textos.ComunidadGenteNombreOtroAlfabeto.En(idioma.ES)
	}
	return ""
}

// CheckVisibleName rechaza un nombre visible nuevo que imite: lo de Imitation y, con letras de otro alfabeto, el que se lea
// como el nombre de una cuenta u organización que ya existe. own son los nombres de cuenta u organización propios, que sí puede
// repetir. El rechazo es un *Error; cualquier otro fallo es de la base.
func CheckVisibleName(ctx context.Context, q store.Querier, name string, own ...string) error {
	if why, ok := imitation(name); ok {
		e := errVisto(KindInvalid, func(ctx context.Context) string { return textos.OrgFNameRejected.T(ctx, name, why.T(ctx)) })
		e.Reason = HandleReserved
		return e
	}
	reading, foreign, ok := asciiReading(name, false)
	if !ok || !foreign {
		return nil
	}
	skeleton := Skeleton(reading)
	if slices.ContainsFunc(own, func(o string) bool { return Skeleton(o) == skeleton }) {
		return nil
	}
	taken, err := q.HandleLookalikeExists(ctx, skeleton)
	if err != nil {
		return err
	}
	if taken {
		e := errCon1(KindConflict, textos.OrgFNameLookalike, name)
		e.Reason = HandleTaken
		return e
	}
	return nil
}

// ProviderName es el nombre visible de quien se da de alta con GitHub o Google: si no pasa CheckAccountName, va el nombre
// corto, para no dejar a la persona sin cuenta.
func ProviderName(ctx context.Context, q store.Querier, name, handle string) (string, error) {
	err := CheckAccountName(ctx, q, name, handle)
	var rejected *Error
	if errors.As(err, &rejected) {
		return handle, nil
	}
	return name, err
}
