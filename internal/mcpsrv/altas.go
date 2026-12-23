package mcpsrv

// Quién puede crear una cuenta: /api/v1/instance/registration. Solo para la persona que administra la instalación. Por aquí
// solo se cierra: quitar un cierre o un dominio bloqueado es aflojar y se hace en la web, con jh o en el servidor.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceRegistration(srv *mcp.Server, s *session) {
	add(srv, "instance_registration", "Quién puede crear una cuenta", "Modo de registro que rige, dominios de correo admitidos y bloqueados y topes de cuentas. Solo lectura; solo para la persona que administra la instalación, con un token sin recortar.", true, s.instanceRegistration)
	add(srv, "set_instance_registration", "Cerrar las altas", "Cierra las altas de TODA la instalación (mode, block_domains, only_domains); por aquí no se reabre nada. Hazlo solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.setInstanceRegistration)
}

type instanceRegistrationIn struct{}

type setInstanceRegistrationIn struct {
	Mode         string   `json:"mode,omitempty" jsonschema:"invite (solo con invitación) o closed (nadie)"`
	BlockDomains []string `json:"block_domains,omitempty" jsonschema:"dominios que se añaden a los bloqueados"`
	OnlyDomains  []string `json:"only_domains,omitempty" jsonschema:"solo se dan de alta correos de estos; si ya hay lista, tienen que estar en ella"`
}

type registrationState struct {
	Effective      string   `json:"effective"`
	Configured     string   `json:"configured"`
	ClosedByAdmin  string   `json:"closed_by_admin"`
	ConfigDomains  []string `json:"config_domains"`
	ConfigBlocked  []string `json:"config_blocked_domains"`
	AdminDomains   []string `json:"admin_domains"`
	AdminBlocked   []string `json:"admin_blocked_domains"`
	Accounts       int      `json:"accounts"`
	MaxAccounts    int      `json:"max_accounts"`
	SignupsLastDay int      `json:"signups_last_day"`
	SignupsPerDay  int      `json:"signups_per_day"`
}

// tighterRegistration arma el cuerpo del PUT con lo pedido, o dice por qué aflojaría lo que rige.
func tighterRegistration(now registrationState, in setInstanceRegistrationIn) (map[string]any, error) {
	body := map[string]any{}
	switch in.Mode {
	case "":
	case "invite":
		if now.ClosedByAdmin == "closed" {
			return nil, errors.New("las altas están cerradas: pasar a invitación las abriría. Hazlo en la web o con «jh instalacion registro poner»")
		}
		body["closed_by_admin"] = in.Mode
	case "closed":
		body["closed_by_admin"] = in.Mode
	default:
		return nil, errors.New("«mode» es invite o closed")
	}
	clean := func(list []string) []string {
		var out []string
		for _, d := range list {
			if d = strings.ToLower(strings.Trim(strings.TrimSpace(d), "@.")); d != "" && !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
		return out
	}
	if add := clean(in.BlockDomains); len(add) > 0 {
		all := slices.Clone(now.AdminBlocked)
		for _, d := range add {
			if !slices.Contains(all, d) {
				all = append(all, d)
			}
		}
		body["admin_blocked_domains"] = all
	}
	if only := clean(in.OnlyDomains); len(only) > 0 {
		for _, d := range only {
			if len(now.AdminDomains) > 0 && !slices.Contains(now.AdminDomains, d) {
				return nil, errors.New("ya hay una lista de dominios admitidos y por aquí solo se recorta: añadir otro se hace en la web o con «jh instalacion registro poner»")
			}
		}
		body["admin_domains"] = only
	}
	if len(body) == 0 {
		return nil, errors.New("di qué cerrar: mode, block_domains u only_domains")
	}
	return body, nil
}

func (s *session) setInstanceRegistration(ctx context.Context, in setInstanceRegistrationIn) (string, error) {
	var now registrationState
	if err := s.get(ctx, "/api/v1/instance/registration", &now); err != nil {
		return "", err
	}
	body, err := tighterRegistration(now, in)
	if err != nil {
		return "", err
	}
	var out registrationState
	if err := s.call(ctx, http.MethodPut, "/api/v1/instance/registration", body, &out); err != nil {
		return "", err
	}
	return registrationText(ctx, out), nil
}

func (s *session) instanceRegistration(ctx context.Context, _ instanceRegistrationIn) (string, error) {
	var out registrationState
	if err := s.get(ctx, "/api/v1/instance/registration", &out); err != nil {
		return "", err
	}
	return registrationText(ctx, out), nil
}

func registrationText(ctx context.Context, out registrationState) string {
	t := newText(ctx, textInput{})
	t.line("Registro: %s (configuración: %s; cerrado por la administración: %q)", out.Effective, out.Configured, out.ClosedByAdmin)
	t.line("Solo dominios (configuración): %s", strings.Join(out.ConfigDomains, ", "))
	t.line("Solo dominios (administración): %s", strings.Join(out.AdminDomains, ", "))
	t.line("Bloqueados (configuración): %s", strings.Join(out.ConfigBlocked, ", "))
	t.line("Bloqueados (administración): %s", strings.Join(out.AdminBlocked, ", "))
	t.line("Cuentas de personas: %d (tope %d; 0 es sin tope)", out.Accounts, out.MaxAccounts)
	t.line("Altas en 24 horas: %d (tope %d; 0 es sin tope)", out.SignupsLastDay, out.SignupsPerDay)
	return t.finish()
}
