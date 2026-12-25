package scim

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
)

// PATCH (RFC 7644 §3.5.2). Se aceptan las formas de Okta y de Entra:
//
//	Okta:  {"op":"replace","value":{"active":false}}                       (sin path, el valor es un objeto)
//	Entra: {"op":"Replace","path":"active","value":"False"}                (op con mayúscula, booleano como texto)
//	       {"op":"Add","path":"members","value":[{"value":"<id>"}]}
//	       {"op":"Remove","path":"members[value eq \"<id>\"]"}
//
// Los atributos que jighub no guarda (teléfonos, dirección, givenName y familyName sueltos…) se ignoran en vez de fallar:
// los proveedores los mandan siempre y un 400 pararía toda la sincronización. Lo que sí se rechaza es una operación mal
// formada, un valor inválido en un atributo que jighub usa o quitar lo que no se puede quitar.

const (
	userSchemaPrefix  = "urn:ietf:params:scim:schemas:core:2.0:user:"
	groupSchemaPrefix = "urn:ietf:params:scim:schemas:core:2.0:group:"
)

type patchOp struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

type patchBody struct {
	Operations []patchOp `json:"Operations"`
}

// patchError es un error de PATCH con su scimType.
type patchError struct {
	scimType string
	msg      string
}

func (e *patchError) Error() string { return e.msg }

func syntax(format string, a ...any) error {
	return &patchError{"invalidSyntax", fmt.Sprintf(format, a...)}
}
func badValue(format string, a ...any) error {
	return &patchError{"invalidValue", fmt.Sprintf(format, a...)}
}

const maxPatchOps = 100

// readOps lee la lista de operaciones, sin mirar todavía cada una.
func readOps(body []byte) ([]patchOp, error) {
	var b patchBody
	if err := json.Unmarshal(body, &b); err != nil {
		return nil, syntax("El cuerpo no es un JSON válido.")
	}
	if len(b.Operations) == 0 {
		return nil, syntax("Falta Operations.")
	}
	return b.Operations, nil
}

func tooManyOps() error {
	return syntax("Hay demasiadas operaciones (el máximo es %d).", maxPatchOps)
}

// verb deja la operación i en minúsculas, o dice que no es ninguna de las tres.
func verb(op *patchOp, i int) error {
	op.Op = strings.ToLower(strings.TrimSpace(op.Op))
	if op.Op != "add" && op.Op != "replace" && op.Op != "remove" {
		return syntax("La operación %d no es add, replace ni remove.", i+1)
	}
	return nil
}

func parseOps(body []byte) ([]patchOp, error) {
	ops, err := readOps(body)
	if err != nil {
		return nil, err
	}
	if len(ops) > maxPatchOps {
		return nil, tooManyOps()
	}
	for i := range ops {
		if err := verb(&ops[i], i); err != nil {
			return nil, err
		}
	}
	return ops, nil
}

// pathParts separa `emails[type eq "work"].value` en cabeza (emails), filtro y subatributo (value), todo en minúsculas
// salvo el filtro.
func pathParts(path, schemaPrefix string) (head, filter, sub string) {
	p := strings.TrimSpace(path)
	if len(p) > len(schemaPrefix) && strings.EqualFold(p[:len(schemaPrefix)], schemaPrefix) {
		p = p[len(schemaPrefix):]
	}
	if i := strings.IndexByte(p, '['); i >= 0 {
		if j := strings.LastIndexByte(p, ']'); j > i {
			filter = p[i+1 : j]
			if j+1 < len(p) && p[j+1] == '.' {
				sub = strings.ToLower(p[j+2:])
			}
			return strings.ToLower(p[:i]), filter, sub
		}
	}
	if i := strings.IndexByte(p, '.'); i >= 0 {
		return strings.ToLower(p[:i]), "", strings.ToLower(p[i+1:])
	}
	return strings.ToLower(p), "", ""
}

func isNull(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

func rawString(raw json.RawMessage) (string, error) {
	if isNull(raw) {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", badValue("Se esperaba un texto.")
	}
	return s, nil
}

// rawBool acepta true y false, y también los textos "true", "false", "True", "False" que manda Entra.
func rawBool(raw json.RawMessage) (bool, error) {
	var b bool
	if err := json.Unmarshal(raw, &b); err == nil {
		return b, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
	}
	return false, badValue("active debe ser true o false.")
}

// ---- Users ----

type multiValue struct {
	Value   string `json:"value"`
	Type    string `json:"type"`
	Primary bool   `json:"primary"`
}

func pickMulti(list []multiValue) string {
	best, rank := "", 0
	for _, m := range list {
		r := 1
		switch {
		case m.Primary:
			r = 3
		case strings.EqualFold(m.Type, "work"):
			r = 2
		}
		if m.Value != "" && r > rank {
			best, rank = m.Value, r
		}
	}
	return best
}

func multiFrom(raw json.RawMessage) (string, error) {
	if isNull(raw) {
		return "", nil
	}
	var list []multiValue
	if err := json.Unmarshal(raw, &list); err != nil {
		// un solo valor suelto, como {"value":"…"} o un texto
		var one multiValue
		if err := json.Unmarshal(raw, &one); err == nil {
			return one.Value, nil
		}
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s, nil
		}
		return "", badValue("Se esperaba una lista de {value, type, primary}.")
	}
	return pickMulti(list), nil
}

type nameBody struct {
	Formatted  string `json:"formatted"`
	GivenName  string `json:"givenName"`
	FamilyName string `json:"familyName"`
}

func (n nameBody) display() string {
	if f := strings.TrimSpace(n.Formatted); f != "" {
		return f
	}
	return strings.TrimSpace(n.GivenName + " " + n.FamilyName)
}

// setUserAttr aplica un atributo (de un path o de una clave de un valor objeto) a la entrada de usuario.
func setUserAttr(in *accounts.ScimUserInput, path string, raw json.RawMessage, remove bool) error {
	head, _, sub := pathParts(path, userSchemaPrefix)
	switch head {
	case "active":
		if remove || isNull(raw) {
			return badValue("active no se puede quitar: usa replace con true o false.")
		}
		v, err := rawBool(raw)
		if err != nil {
			return err
		}
		in.Active = &v
	case "username":
		if remove || isNull(raw) {
			return badValue("userName no se puede quitar.")
		}
		v, err := rawString(raw)
		if err != nil {
			return err
		}
		in.UserName = &v
	case "externalid":
		v := ""
		if !remove {
			var err error
			if v, err = rawString(raw); err != nil {
				return err
			}
		}
		in.ExternalID = &v
	case "displayname":
		if remove || isNull(raw) {
			return nil // el nombre es obligatorio en jighub: quitarlo no cambia nada
		}
		v, err := rawString(raw)
		if err != nil {
			return err
		}
		in.DisplayName = &v
	case "name":
		if remove || isNull(raw) {
			return nil
		}
		if sub == "formatted" {
			v, err := rawString(raw)
			if err != nil {
				return err
			}
			if v != "" {
				in.DisplayName = &v
			}
			return nil
		}
		if sub != "" {
			return nil // givenName y familyName sueltos: jighub guarda un solo nombre
		}
		var n nameBody
		if err := json.Unmarshal(raw, &n); err != nil {
			return badValue("name debe ser un objeto.")
		}
		if d := n.display(); d != "" && (n.Formatted != "" || (n.GivenName != "" && n.FamilyName != "")) {
			in.DisplayName = &d
		}
	case "emails":
		if remove || isNull(raw) {
			return nil
		}
		v, err := multiFrom(raw)
		if err != nil {
			return err
		}
		if v != "" {
			in.Email = &v
		}
	case "roles":
		if remove || isNull(raw) {
			return nil
		}
		v, err := multiFrom(raw)
		if err != nil {
			return err
		}
		if v != "" {
			in.Role = &v
		}
	}
	return nil
}

// UserPatch convierte las operaciones de un PATCH de usuario en lo que hay que cambiar.
func UserPatch(body []byte) (accounts.ScimUserInput, error) {
	var in accounts.ScimUserInput
	ops, err := parseOps(body)
	if err != nil {
		return in, err
	}
	for i, op := range ops {
		remove := op.Op == "remove"
		if strings.TrimSpace(op.Path) == "" {
			if remove {
				return in, syntax("La operación %d: remove necesita path.", i+1)
			}
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(op.Value, &obj); err != nil {
				return in, syntax("La operación %d: sin path, el valor debe ser un objeto.", i+1)
			}
			for k, v := range obj {
				if err := setUserAttr(&in, k, v, false); err != nil {
					return in, err
				}
			}
			continue
		}
		if err := setUserAttr(&in, op.Path, op.Value, remove); err != nil {
			return in, err
		}
	}
	return in, nil
}

// ---- Groups ----

var memberFilterRe = regexp.MustCompile(`(?i)^\s*value\s+eq\s+"([^"]+)"\s*$`)

type memberBody struct {
	Value string `json:"value"`
}

// memberIDs lee una lista de miembros. Lo que no es un id de usuario de este servidor vuelve aparte (rejected): no estropea
// al resto de la lista.
func memberIDs(raw json.RawMessage) (ids []uuid.UUID, rejected []string, err error) {
	if isNull(raw) {
		return nil, nil, nil
	}
	var list []memberBody
	if err := json.Unmarshal(raw, &list); err != nil {
		var one memberBody
		if err := json.Unmarshal(raw, &one); err != nil || one.Value == "" {
			return nil, nil, badValue("members debe ser una lista de {value}.")
		}
		list = []memberBody{one}
	}
	ids = make([]uuid.UUID, 0, len(list))
	for _, m := range list {
		id, err := uuid.Parse(strings.TrimSpace(m.Value))
		if err != nil {
			rejected = append(rejected, m.Value)
			continue
		}
		ids = append(ids, id)
	}
	return ids, rejected, nil
}

func without(list []uuid.UUID, drop []uuid.UUID) []uuid.UUID {
	skip := map[uuid.UUID]bool{}
	for _, d := range drop {
		skip[d] = true
	}
	out := list[:0:0]
	for _, v := range list {
		if !skip[v] {
			out = append(out, v)
		}
	}
	return out
}

// setGroupAttr aplica un atributo de grupo. op es add, replace o remove.
func setGroupAttr(in *accounts.ScimGroupInput, op, path string, raw json.RawMessage) error {
	head, filter, _ := pathParts(path, groupSchemaPrefix)
	switch head {
	case "displayname":
		if op == "remove" || isNull(raw) {
			return nil
		}
		v, err := rawString(raw)
		if err != nil {
			return err
		}
		in.DisplayName = &v
	case "externalid":
		v := ""
		if op != "remove" {
			var err error
			if v, err = rawString(raw); err != nil {
				return err
			}
		}
		in.ExternalID = &v
	case "members":
		switch op {
		case "add":
			ids, rejected, err := memberIDs(raw)
			if err != nil {
				return err
			}
			in.Rejected = append(in.Rejected, rejected...)
			in.Add = append(without(in.Add, ids), ids...)
			in.Remove = without(in.Remove, ids)
		case "replace":
			if isNull(raw) { // para vaciar el grupo está [] (o el remove sin filtro): un replace sin value no dice nada
				return badValue("Un replace de members necesita value: la lista nueva, o [] para dejar el grupo vacío.")
			}
			ids, rejected, err := memberIDs(raw)
			if err != nil {
				return err
			}
			if ids == nil {
				ids = []uuid.UUID{}
			}
			in.SetMembers, in.Add, in.Remove, in.Rejected = &ids, nil, nil, rejected
		case "remove": // quitar a quien no es un id de este servidor no cambia nada
			var ids []uuid.UUID
			if filter != "" {
				m := memberFilterRe.FindStringSubmatch(filter)
				if m == nil {
					return &patchError{"invalidFilter", "El filtro de members solo admite value eq \"id\"."}
				}
				if id, err := uuid.Parse(m[1]); err == nil {
					ids = []uuid.UUID{id}
				}
			} else if !isNull(raw) {
				var err error
				if ids, _, err = memberIDs(raw); err != nil {
					return err
				}
			} else { // remove members sin filtro ni valor: vaciar el grupo
				none := []uuid.UUID{}
				in.SetMembers, in.Add, in.Remove, in.Rejected = &none, nil, nil, nil
				return nil
			}
			in.Remove = append(without(in.Remove, ids), ids...)
			in.Add = without(in.Add, ids)
		}
	}
	return nil
}

// GroupPatch convierte las operaciones de un PATCH de grupo en lo que hay que cambiar. Con un error devuelve además lo que
// entendió de las demás operaciones: de ahí salen las bajas, que se aplican igual.
func GroupPatch(body []byte) (accounts.ScimGroupInput, error) {
	var in accounts.ScimGroupInput
	ops, err := readOps(body)
	if err != nil {
		return in, err
	}
	var first error
	note := func(err error) {
		if first == nil {
			first = err
		}
	}
	if len(ops) > maxPatchOps {
		note(tooManyOps())
	}
	for i := range ops {
		if err := verb(&ops[i], i); err != nil {
			note(err)
			continue
		}
		op := ops[i]
		if strings.TrimSpace(op.Path) != "" {
			note(setGroupAttr(&in, op.Op, op.Path, op.Value))
			continue
		}
		if op.Op == "remove" {
			note(syntax("La operación %d: remove necesita path.", i+1))
			continue
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(op.Value, &obj); err != nil {
			note(syntax("La operación %d: sin path, el valor debe ser un objeto.", i+1))
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(obj)) {
			note(setGroupAttr(&in, op.Op, k, obj[k]))
		}
	}
	return in, first
}
