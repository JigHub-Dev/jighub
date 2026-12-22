package accounts

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/store"
)

// Nombres que suenan a la plataforma o a quien la administra: ni personas, ni organizaciones, ni agentes nuevos.
var platformNames = []string{
	"jig", "jigd", "jighub", "jighub-team", "admin", "admins", "administrador", "administrator", "root", "system", "sistema",
	"soporte", "support", "official", "oficial",
}

// Agentes de código conocidos: ni personas ni organizaciones. El agente de cada cual sí puede llamarse como su herramienta.
var codingAgents = []string{"claude", "claude-code", "codex", "gemini", "copilot", "cursor", "opencode", "windsurf"}

// Otros nombres que no puede elegir una persona ni una organización, además de las rutas de Reserved.
var impersonation = []string{
	"sysadmin", "superuser", "owner", "dueno", "staff", "team", "equipo-jighub", "help", "helpdesk", "seguridad", "security",
	"abuse", "abuso", "postmaster", "webmaster", "hostmaster", "noreply", "no-reply", "info", "contacto", "contact", "billing",
	"facturacion", "legal", "privacidad", "privacy", "moderador", "moderator", "www", "mail", "ghost", "anonymous", "anonimo",
	"null", "undefined",
}

var platformSkeletons = skeletonSet(platformNames)

var skeletons = func() map[string]bool {
	m := skeletonSet(platformNames, codingAgents, impersonation)
	for n := range Reserved {
		m[Skeleton(n)] = true
	}
	return m
}()

func skeletonSet(lists ...[]string) map[string]bool {
	m := map[string]bool{}
	for _, list := range lists {
		for _, n := range list {
			m[Skeleton(n)] = true
		}
	}
	return m
}

func reservedLookalike(name string) error {
	return &Error{Kind: KindInvalid, Reason: HandleReserved, Msg: fmt.Sprintf("«%s» está reservado o se parece demasiado a un nombre reservado. Elige otro.", name)}
}

// CheckAgentHandle comprueba el nombre de un agente nuevo: válido y que no suene a la plataforma.
func CheckAgentHandle(name string) error {
	if err := ValidHandle(name); err != nil {
		return err
	}
	if platformSkeletons[Skeleton(name)] {
		return reservedLookalike(name)
	}
	return nil
}

var confusables = strings.NewReplacer("0", "o", "1", "l", "i", "l", "5", "s")

// Skeleton reduce un nombre a lo que se ve: sin guiones, en minúsculas y con las letras que se confunden reducidas a una
// (rn y m, vv y w, 0 y o, 1, i y l, 5 y s). Es la misma función que jighub_esqueleto en la base.
func Skeleton(name string) string {
	s := strings.ReplaceAll(strings.ToLower(name), "-", "")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "rn", "m"), "vv", "w")
	return confusables.Replace(s)
}

// CheckNewHandle comprueba el nombre que alguien elige para su cuenta nueva: válido, no reservado y que no se confunda con
// una cuenta, un nombre anterior de una cuenta o una organización que ya existen.
func CheckNewHandle(ctx context.Context, q store.Querier, name string) error {
	if err := ValidHandle(name); err != nil {
		return err
	}
	skeleton := Skeleton(name)
	if skeletons[skeleton] || Impersonates(name) {
		return reservedLookalike(name)
	}
	taken, err := q.HandleLookalikeExists(ctx, skeleton)
	if err != nil {
		return err
	}
	if taken {
		return &Error{Kind: KindConflict, Reason: HandleTaken, Msg: fmt.Sprintf("«%s» ya está en uso o se parece demasiado a un nombre que ya existe. Elige otro.", name)}
	}
	return nil
}

// Motivos por los que un nombre nuevo no vale: códigos cortos, para el registro del servidor y para las propuestas.
const (
	HandleFormat   = "formato"
	HandleReserved = "reservado"
	HandleTaken    = "ocupado"
)

// HandleReason es el motivo de un error de ValidHandle o CheckNewHandle; vacío si es de otra cosa.
func HandleReason(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Reason
	}
	return ""
}

var (
	accentFold = strings.NewReplacer("á", "a", "à", "a", "ä", "a", "â", "a", "ã", "a", "é", "e", "è", "e", "ë", "e", "ê", "e",
		"í", "i", "ì", "i", "ï", "i", "î", "i", "ó", "o", "ò", "o", "ö", "o", "ô", "o", "õ", "o", "ú", "u", "ù", "u", "ü", "u", "û", "u",
		"ñ", "n", "ç", "c")
	handleSeparators = regexp.MustCompile(`[\s._-]*[\s._][\s._-]*`)
	notInHandle      = regexp.MustCompile(`[^a-z0-9-]+`)
)

// NormalizeHandle corrige lo que no merece un rechazo: mayúsculas y acentos, y espacios, puntos o guiones bajos, que pasan a
// ser un guion. Una dirección de correo se deja como está (en minúsculas): se rechaza y se propone otra cosa.
func NormalizeHandle(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if strings.Contains(s, "@") {
		return s
	}
	return strings.Trim(handleSeparators.ReplaceAllString(accentFold.Replace(s), "-"), "-")
}

// SuggestHandle busca un nombre libre: el pedido con un número si estaba ocupado, lo aprovechable de lo escrito si tenía mal
// formato y, si no, algo sacado de las pistas (el correo de quien se da de alta). Vacío si no encuentra ninguno.
func SuggestHandle(ctx context.Context, q store.Querier, reason, name string, hints ...string) (string, error) {
	var candidates []string
	switch reason {
	case HandleTaken:
		for n := 2; n <= 6; n++ {
			candidates = append(candidates, name[:min(len(name), 37)]+"-"+strconv.Itoa(n))
		}
	case HandleFormat:
		candidates = append(candidates, name)
	}
	for _, h := range hints {
		candidates = append(candidates, h, h+"-2", h+"-3")
	}
	for _, c := range candidates {
		c, _, _ = strings.Cut(c, "@")
		c = notInHandle.ReplaceAllString(NormalizeHandle(c), "")
		c = strings.Trim(c[:min(len(c), 39)], "-")
		err := CheckNewHandle(ctx, q, c)
		if err == nil {
			return c, nil
		}
		if HandleReason(err) == "" {
			return "", err
		}
	}
	return "", nil
}
