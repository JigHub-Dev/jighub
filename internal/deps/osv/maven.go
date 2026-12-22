package osv

// El orden de Maven (ComparableVersion): «.» separa, «-» y el paso de cifra a letra abren una sublista, los ceros y los
// calificadores de versión final sobran al final, y alpha < beta < milestone < rc < snapshot < final < sp < lo demás.

import (
	"slices"
	"strings"
)

type mavenKind int

const (
	mavenInt mavenKind = iota
	mavenText
	mavenList
)

type mavenItem struct {
	kind  mavenKind
	value string // cifras o calificador
	list  []*mavenItem
}

// maxMavenItems acota la anidación: una versión real tiene unas pocas piezas.
const maxMavenItems = 64

var mavenQualifiers = []string{"alpha", "beta", "milestone", "rc", "snapshot", "", "sp"}

func mavenToken(digits bool, s string, followedByDigit bool) *mavenItem {
	if digits {
		return &mavenItem{kind: mavenInt, value: strings.TrimLeft(s, "0")}
	}
	if followedByDigit && len(s) == 1 {
		switch s {
		case "a":
			s = "alpha"
		case "b":
			s = "beta"
		case "m":
			s = "milestone"
		}
	}
	switch s {
	case "ga", "final", "release":
		s = ""
	case "cr":
		s = "rc"
	}
	return &mavenItem{kind: mavenText, value: s}
}

func parseMaven(s string) (*mavenItem, bool) {
	s = strings.ToLower(s)
	if s == "" {
		return nil, false
	}
	root := &mavenItem{kind: mavenList}
	list, lists, items := root, []*mavenItem{root}, 0
	add := func(i *mavenItem) {
		list.list = append(list.list, i)
		items++
	}
	open := func() {
		child := &mavenItem{kind: mavenList}
		add(child)
		list = child
		lists = append(lists, child)
	}
	zero := func() *mavenItem { return &mavenItem{kind: mavenInt} }
	digits, start := false, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '.' || c == '-':
			if i == start {
				add(zero())
			} else {
				add(mavenToken(digits, s[start:i], false))
			}
			start = i + 1
			if c == '-' {
				open()
			}
		case c >= '0' && c <= '9':
			if !digits && i > start {
				if len(list.list) > 0 {
					open()
				}
				add(mavenToken(false, s[start:i], true))
				start = i
				open()
			}
			digits = true
		default:
			if digits && i > start {
				add(mavenToken(true, s[start:i], false))
				start = i
				open()
			}
			digits = false
		}
		if items > maxMavenItems {
			return nil, false
		}
	}
	if len(s) > start {
		if !digits && len(list.list) > 0 {
			open()
		}
		add(mavenToken(digits, s[start:], false))
	}
	for _, l := range slices.Backward(lists) { // de dentro afuera
		l.trim()
	}
	return root, true
}

// trim quita del final lo que no cambia el orden: ceros, calificadores de versión final y listas vacías.
func (l *mavenItem) trim() {
	for i := len(l.list) - 1; i >= 0; i-- {
		it := l.list[i]
		if (it.kind == mavenList && len(it.list) == 0) || (it.kind != mavenList && it.value == "") {
			l.list = slices.Delete(l.list, i, i+1)
		} else if it.kind != mavenList {
			return
		}
	}
}

// qualifierKey ordena los calificadores como texto: los conocidos por su puesto y el resto detrás, alfabéticos.
func qualifierKey(q string) string {
	if i := slices.Index(mavenQualifiers, q); i >= 0 {
		return string(rune('0' + i))
	}
	return "7-" + q
}

// compareMaven compara dos piezas; nil es «aquí la otra versión ya se acabó».
func compareMaven(a, b *mavenItem) int {
	if a == nil {
		if b == nil {
			return 0
		}
		return -compareMaven(b, nil)
	}
	switch a.kind {
	case mavenInt:
		switch {
		case b == nil:
			if a.value == "" {
				return 0
			}
			return 1
		case b.kind == mavenInt:
			return compareNum(a.value, b.value)
		}
		return 1
	case mavenText:
		switch {
		case b == nil:
			return strings.Compare(qualifierKey(a.value), qualifierKey(""))
		case b.kind == mavenText:
			return strings.Compare(qualifierKey(a.value), qualifierKey(b.value))
		}
		return -1
	}
	switch {
	case b == nil:
		for _, i := range a.list {
			if c := compareMaven(i, nil); c != 0 {
				return c
			}
		}
		return 0
	case b.kind == mavenInt:
		return -1
	case b.kind == mavenText:
		return 1
	}
	for i := range max(len(a.list), len(b.list)) {
		var x, y *mavenItem
		if i < len(a.list) {
			x = a.list[i]
		}
		if i < len(b.list) {
			y = b.list[i]
		}
		if c := compareMaven(x, y); c != 0 {
			return c
		}
	}
	return 0
}
