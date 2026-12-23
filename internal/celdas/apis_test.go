package celdas

import (
	"context"
	"strings"
	"testing"
)

func TestCompareOpenAPI(t *testing.T) {
	before := []byte("openapi: 3.0.0\ninfo: {title: T}\npaths:\n  /a:\n    get: {responses: {\"200\": {description: ok}}}\n")
	after := []byte("openapi: 3.0.0\ninfo: {title: T}\npaths:\n  /a:\n    get: {responses: {\"200\": {description: ok}}}\n  /nueva:\n    post: {responses: {\"201\": {description: hecho}}}\n")
	res := Compare(context.Background(), "openapi.yaml", "openapi.yaml", before, after)
	if res.Kind != "documento" || res.Why != "" {
		t.Fatalf("%+v", res)
	}
	if res := Compare(context.Background(), "openapi.yaml", "openapi.yaml", before, []byte("hola")); !strings.Contains(res.Why, "OpenAPI") {
		t.Errorf("%+v", res)
	}
}
