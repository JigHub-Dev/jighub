package issueload

// La línea de tiempo del archivo. De cada clase solo entran sus claves (issuefile.EventKeys), y de cada clave solo un valor de
// la forma que las pantallas esperan.

import (
	"regexp"
	"strconv"
	"time"

	"jighub/internal/issuefile"
	"jighub/internal/issues"
)

var reTarget = regexp.MustCompile(`^(?:([A-Za-z0-9._-]{1,100})/)?([A-Za-z0-9._-]{0,100})([#@])([0-9]{1,12})$`)

func str(v any, n int) string {
	s, _ := v.(string)
	return line(s, n)
}

func num(v any) (int64, bool) {
	f, ok := v.(float64)
	if !ok || f < 1 || f > 1e12 || f != float64(int64(f)) {
		return 0, false
	}
	return int64(f), true
}

// eventData limpia los datos de un evento; ok es false si el evento no entra.
func (l *loading) eventData(kind string, in map[string]any) (out map[string]any, ok bool) {
	keys, ok := issuefile.EventKeys[kind]
	if !ok {
		return nil, false
	}
	out = map[string]any{}
	// Lo que nombra otro proyecto del origen aquí podría ser uno distinto con el mismo nombre: queda como «otro proyecto».
	elsewhere := false
	if p, has := in["project"]; has {
		s, _ := p.(string)
		elsewhere = s != l.refs.project
	}
	for _, k := range keys {
		v, has := in[k]
		if !has {
			continue
		}
		switch k {
		case "project", "released": // de otro proyecto: no viajan
		case "tx", "revert":
			if n, ok := num(v); ok && !elsewhere && l.lands[n] {
				out[k] = n
			}
		case "of":
			if n, ok := num(v); ok && l.has(n) {
				out[k] = n
			}
		case "n":
			// En una relación es un issue de aquí; en una transferencia, el número que tiene en el otro proyecto.
			if kind == "transferred_in" || kind == "transferred_out" {
				continue
			}
			n, ok := num(v)
			if !ok || !l.has(n) {
				return nil, false
			}
			out[k] = n
		case "by":
			n, ok := num(v)
			if !ok || !l.has(n) {
				return nil, false
			}
			out[k] = n
		case "who", "closed_by":
			out[k] = person(str(v, 100))
		case "kind":
			out[k] = oneOf(str(v, 10), "person", "agent")
		case "reason":
			switch kind {
			case "closed":
				out[k] = oneOf(str(v, 20), issues.Resolved, "not_planned", "duplicate")
			default:
				out[k] = oneOf(str(v, 20), issues.LockReasons...)
			}
		case "title", "from", "to", "milestone_lost", "label":
			s := str(v, 200)
			if (kind == "retyped" && (k == "from" || k == "to")) || (kind == "moved") {
				s = oneOf(s, "todo", "doing", "review", "issue", "pregunta", "idea")
			}
			// En un cambio de fecha límite, los extremos son días o nada.
			if kind == "due" {
				if _, err := time.Parse(time.DateOnly, s); err != nil {
					s = ""
				}
			}
			out[k] = s
		case "color":
			if s := str(v, 6); reHex.MatchString(s) {
				out[k] = s
			}
		case "rel":
			if kind == "linked" || kind == "unlinked" {
				out[k] = oneOf(str(v, 20), "relates", "fixes", "follows")
			} else {
				out[k] = oneOf(str(v, 20), "parent", "child", "blocked_by", "blocks")
			}
		case "transfer", "on", "first", "from_purged", "to_purged":
			if b, ok := v.(bool); ok {
				out[k] = b
			}
		case "labels_lost":
			list, _ := v.([]any)
			var names []string
			for _, x := range list[:min(len(list), 50)] {
				names = append(names, str(x, 50))
			}
			out[k] = names
		case "target":
			if t, ok := l.target(str(v, 250)); ok {
				out[k] = t
			} else {
				out["hidden"] = true
			}
		}
	}
	if elsewhere || kind == "transferred_in" || kind == "transferred_out" {
		out["hidden"] = true
	}
	return out, true
}

// target deja el destino de un enlace como `#N` o `@N` si aquí es lo mismo.
func (l *loading) target(s string) (string, bool) {
	m := reTarget.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	n, err := strconv.ParseUint(m[4], 10, 64)
	if err != nil || (m[1] != "" && m[1] != l.refs.org) || (m[2] != "" && m[2] != l.refs.project) || (m[1] != "" && m[2] == "") {
		return "", false
	}
	if (m[3] == "#" && !l.refs.item(n)) || (m[3] == "@" && !l.refs.land(n)) {
		return "", false
	}
	return m[3] + m[4], true
}
