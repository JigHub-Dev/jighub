package ui

import (
	"context"
	"strings"
	"testing"
)

// El campo dice su tope, para que el navegador no deje escribir un texto que luego se corta o se rechaza.
func TestTextAreaMaxLength(t *testing.T) {
	var b strings.Builder
	if err := TextArea(FieldProps{ID: "x", MaxLength: 1000}).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `maxlength="1000"`) {
		t.Errorf("sin maxlength: %s", b.String())
	}
}
