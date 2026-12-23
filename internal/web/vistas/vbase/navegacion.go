package vbase

import (
	"context"
)

type CtxNav struct{}

func navDataOf(ctx context.Context) map[string]string {
	read, ok := ctx.Value(CtxNav{}).(func(context.Context) map[string]string)
	if !ok {
		return map[string]string{}
	}
	return read(ctx)
}

// SwitchItem es un proyecto del selector de la cabecera.
type SwitchItem struct {
	Href, Owner, Name string
	Tip, Green        uint64
	Current           bool
}
