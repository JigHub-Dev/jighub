package mcpsrv

// lock_environment y unlock_environment (deployments/bloqueo.go).

import (
	"context"
	"errors"
	"strings"
)

type lockEnvironmentInput struct {
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Environment string `json:"environment" jsonschema:"nombre del entorno"`
	Reason      string `json:"reason" jsonschema:"por qué se bloquea; lo lee quien quiera desplegar"`
}

func (s *session) environmentPath(project, environment string) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	name, err := segment(environment, "environment")
	if err != nil {
		return "", err
	}
	return base + "/environments/" + name, nil
}

func (s *session) lockEnvironment(ctx context.Context, in lockEnvironmentInput) (string, error) {
	path, err := s.environmentPath(in.Project, in.Environment)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Reason) == "" {
		return "", errors.New("falta «reason»")
	}
	if err := s.post(ctx, path+"/lock", map[string]any{"reason": in.Reason}, nil); err != nil {
		return "", err
	}
	return s.dice("Bloqueado: en ese entorno no empieza ningún despliegue, salvo la vuelta atrás. Desbloquéalo (unlock_environment) cuando termine lo que te hizo bloquearlo."), nil
}

func (s *session) unlockEnvironment(ctx context.Context, in rollbackInput) (string, error) {
	path, err := s.environmentPath(in.Project, in.Environment)
	if err != nil {
		return "", err
	}
	if err := s.post(ctx, path+"/unlock", nil, nil); err != nil {
		return "", err
	}
	return s.dice("Desbloqueado."), nil
}
