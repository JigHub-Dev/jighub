package accounts

// Cierre de altas desde la administración: sin redesplegar, quien administra la instalación puede hacer el registro más
// estricto que JIGHUB_SIGNUP, JIGHUB_SIGNUP_DOMAINS y JIGHUB_SIGNUP_BLOCKED_DOMAINS. Nunca más abierto: abrir se hace en la
// configuración del servidor. Sirve para cortar una oleada de altas o para pasar a «solo con invitación» un rato.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Claves de instance_settings. Sin fila, o vacía, manda la configuración.
const (
	SettingSignupPolicy  = "signup_policy"
	SettingSignupDomains = "signup_domains"
	SettingSignupBlocked = "signup_blocked_domains"
)

// MaxSignupDomains es cuántos dominios caben en cada lista.
const MaxSignupDomains = 100

// SignupRules es lo que la administración ha cerrado además de la configuración.
type SignupRules struct {
	Policy  string   // "", "invite" o "closed"
	Domains []string // si no está vacío, además de los de la configuración, el correo tiene que ser de uno de estos
	Blocked []string // dominios (y sus subdominios) que no abren cuenta
}

// Empty dice si no hay nada cerrado desde la administración.
func (r SignupRules) Empty() bool {
	return r.Policy == "" && len(r.Domains) == 0 && len(r.Blocked) == 0
}

// ReadSignupRules lee lo que haya puesto la administración.
func ReadSignupRules(ctx context.Context, q store.Querier) (SignupRules, error) {
	var r SignupRules
	read := func(key string) (string, error) {
		v, err := q.GetInstanceSetting(ctx, key)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", nil
		}
		return v, err
	}
	policy, err := read(SettingSignupPolicy)
	if err != nil {
		return r, err
	}
	domains, err := read(SettingSignupDomains)
	if err != nil {
		return r, err
	}
	blocked, err := read(SettingSignupBlocked)
	if err != nil {
		return r, err
	}
	r.Policy = policy
	r.Domains, r.Blocked = strings.Fields(domains), strings.Fields(blocked)
	return r, nil
}

// signupRank ordena los modos de registro de más abierto a más cerrado. Uno desconocido cuenta como cerrado.
func signupRank(policy string) int {
	switch policy {
	case "open":
		return 0
	case "invite":
		return 1
	}
	return 2
}

// StricterPolicy devuelve el modo que rige: el de la configuración, salvo que la administración haya puesto uno más cerrado.
func StricterPolicy(configured, override string) string {
	if override == "" || signupRank(override) <= signupRank(configured) {
		return configured
	}
	return override
}

// DomainBlocked dice si el dominio, o uno del que cuelga, está en la lista.
func DomainBlocked(domain string, blocked []string) bool {
	domain = strings.ToLower(domain)
	for domain != "" {
		if slices.Contains(blocked, domain) {
			return true
		}
		_, domain, _ = strings.Cut(domain, ".")
	}
	return false
}

// ParseDomains lee una lista de dominios separados por comas, espacios o líneas; admite la arroba delante.
func ParseDomains(s string) ([]string, error) {
	var out []string
	for _, d := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r' || r == '\t' }) {
		d = strings.ToLower(strings.TrimPrefix(d, "@"))
		if !validDomain(d) {
			return nil, invalid("«%s» no es un dominio: escribe algo como empresa.com.", d)
		}
		if !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	if len(out) > MaxSignupDomains {
		return nil, invalid("Caben %d dominios como mucho en cada lista.", MaxSignupDomains)
	}
	slices.Sort(out)
	return out, nil
}

// validDomain admite nombres ASCII con punto (los internacionales, en punycode).
func validDomain(d string) bool {
	if len(d) > 253 || !strings.Contains(d, ".") {
		return false
	}
	for _, label := range strings.Split(d, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}

// CheckSignupRules dice si lo que se quiere cerrar vale. configuredDomains es JIGHUB_SIGNUP_DOMAINS: si existe, un dominio
// admitido tiene que estar entre ellos, porque la administración no abre nada.
func CheckSignupRules(in SignupRules, configuredDomains []string) error {
	switch in.Policy {
	case "", "invite", "closed":
	default:
		return invalid("Desde aquí el registro solo se puede dejar con invitación o cerrado; abrirlo se hace en JIGHUB_SIGNUP.")
	}
	if len(configuredDomains) > 0 {
		for _, d := range in.Domains {
			if !slices.Contains(configuredDomains, d) {
				return invalid("«%s» no está entre los dominios de JIGHUB_SIGNUP_DOMAINS: desde aquí solo se puede quitar, no añadir.", d)
			}
		}
	}
	return nil
}

// mustChangeSignup es mustAdmin, y además admite el token sin recortar de quien administra que lleva instance.manage (la
// API), como el aviso de la instalación.
func (s *Service) mustChangeSignup(ctx context.Context, c Caller) error {
	if t := c.Actor.Token; t != nil && c.Actor.IsHuman() && t.Permissions[authz.InstanceManage] && !t.ListsProjects() {
		c.Actor.Token = nil // c es una copia: la auditoría sigue apuntando el token
	}
	return s.mustAdmin(ctx, c, "altas")
}

// SetSignupRules guarda lo que la administración cierra (CheckSignupRules).
func (s *Service) SetSignupRules(ctx context.Context, c Caller, in SignupRules, configuredDomains []string) error {
	if err := s.mustChangeSignup(ctx, c); err != nil {
		return err
	}
	if err := CheckSignupRules(in, configuredDomains); err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		by := c.Actor.ID
		if err := WriteSignupRules(ctx, q, in, &by); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.SignupRulesChanged, ResourceKind: "instance", ResourceID: "altas", IP: c.IP,
			Detail: map[string]any{"registro": in.Policy, "dominios": in.Domains, "bloqueados": in.Blocked}}.By(c.Actor))
	})
}

// WriteSignupRules escribe las tres claves. No decide quién puede: lo llaman SetSignupRules y «jighub admin registro».
func WriteSignupRules(ctx context.Context, q store.Querier, in SignupRules, by *uuid.UUID) error {
	for _, kv := range [][2]string{
		{SettingSignupPolicy, in.Policy},
		{SettingSignupDomains, strings.Join(in.Domains, " ")},
		{SettingSignupBlocked, strings.Join(in.Blocked, " ")},
	} {
		if err := q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: kv[0], Value: kv[1], UpdatedBy: by}); err != nil {
			return err
		}
	}
	return nil
}
