package vbase

import "context"

type receiveOnlyKey struct{}

// WithReceiveOnly marca la petición de un proyecto enlazado (`jig push`): sus páginas no ofrecen cambiar el código.
func WithReceiveOnly(ctx context.Context) context.Context {
	return context.WithValue(ctx, receiveOnlyKey{}, true)
}

// ReceiveOnly dice si el proyecto de la petición solo recibe.
func ReceiveOnly(ctx context.Context) bool {
	on, _ := ctx.Value(receiveOnlyKey{}).(bool)
	return on
}
