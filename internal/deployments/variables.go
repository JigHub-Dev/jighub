package deployments

// Variables de un entorno (lo que el guion necesita saber de ese sitio: una región, un nombre de grupo) y su insignia pública.
// Las ve quien lee el proyecto, así que no son para secretos: lo que parece una clave no se guarda.

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"jighub/internal/claves"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	MaxVariables     = 50
	MaxVariableValue = 1000
)

var variableName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// ParseVariables lee una variable por línea, «NOMBRE=valor». Las líneas vacías no cuentan.
func ParseVariables(text string) (map[string]string, error) {
	out := map[string]string{}
	for i, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			// La línea no se repite en el aviso: podría ser una clave pegada.
			return nil, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaDVarLine.T(ctx, i+1) })
		}
		name = strings.TrimSpace(name)
		if _, dup := out[name]; dup {
			return nil, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaDVarRepeat.T(ctx, i+1) })
		}
		out[name] = value
	}
	return out, nil
}

// VariableNames son los nombres, en orden.
func VariableNames(v map[string]string) []string {
	out := make([]string, 0, len(v))
	for k := range v {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// FormatVariables es lo contrario de ParseVariables.
func FormatVariables(v map[string]string) string {
	var b strings.Builder
	for _, name := range VariableNames(v) {
		b.WriteString(name + "=" + v[name] + "\n")
	}
	return b.String()
}

// encodeVariables comprueba las variables y las deja como se guardan.
func encodeVariables(v map[string]string) ([]byte, error) {
	if len(v) > MaxVariables {
		return nil, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaDVarMax.T(ctx, MaxVariables) })
	}
	for _, name := range VariableNames(v) {
		value := v[name]
		if !variableName.MatchString(name) {
			return nil, textos.EntregaAConTexto(invalid("%s", textos.EntregaDVarName.En(idioma.ES)), textos.EntregaDVarName)
		}
		if utf8.RuneCountInString(value) > MaxVariableValue || strings.ContainsAny(value, "\r\n\x00") {
			return nil, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaDVarValue.T(ctx, name, MaxVariableValue) })
		}
		if len(claves.Scan("entorno.env", []byte(name+"="+value+"\n"))) > 0 {
			return nil, invalidEntregaA(func(ctx context.Context) string { return textos.EntregaDVarSecret.T(ctx, name) })
		}
	}
	if v == nil {
		v = map[string]string{}
	}
	return json.Marshal(v)
}

func decodeVariables(raw []byte) map[string]string {
	out := map[string]string{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out) // la base solo admite un objeto; si algo no es texto, se queda fuera
	}
	return out
}

// Badge es lo que enseña la insignia de un entorno: el @N puesto (0 si nada). ok es falso si el entorno no existe o no la publica.
// Quien llama comprueba que el proyecto se vea sin cuenta.
func (s *Service) Badge(ctx context.Context, p store.Project, name string) (tx uint64, ok bool, err error) {
	envs, err := s.q.ListEnvironments(ctx, p.ID)
	if err != nil {
		return 0, false, err
	}
	for _, e := range envs {
		if e.Name != name || !e.PublicBadge {
			continue
		}
		current, err := s.current(ctx, p)
		if err != nil {
			return 0, false, err
		}
		return uint64(current[e.ID].Tx), true, nil
	}
	return 0, false, nil
}
