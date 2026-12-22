// Package calc evalúa expresiones aritméticas sencillas con paréntesis y los cuatro operadores.
package calc

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// ErrDivisionPorCero se devuelve al dividir entre cero.
var ErrDivisionPorCero = errors.New("división entre cero")

// Token es una pieza léxica de la expresión.
type Token struct {
	Tipo  string // "num", "op", "(" o ")"
	Valor string
}

// Analizador convierte texto en fichas y las evalúa por descenso recursivo.
type Analizador struct {
	fichas []Token
	pos    int
}

// Fichas separa la expresión en números, operadores y paréntesis.
func Fichas(expr string) ([]Token, error) {
	var out []Token
	runas := []rune(expr)
	for i := 0; i < len(runas); {
		r := runas[i]
		switch {
		case unicode.IsSpace(r):
			i++
		case unicode.IsDigit(r) || r == '.':
			j := i
			for j < len(runas) && (unicode.IsDigit(runas[j]) || runas[j] == '.') {
				j++
			}
			out = append(out, Token{"num", string(runas[i:j])})
			i = j
		case strings.ContainsRune("+-*/", r):
			out = append(out, Token{"op", string(r)})
			i++
		case r == '(' || r == ')':
			out = append(out, Token{string(r), string(r)})
			i++
		default:
			return nil, fmt.Errorf("carácter inesperado %q en la posición %d", r, i)
		}
	}
	return out, nil
}

// Evaluar calcula el valor de una expresión como "2 * (3 + 4)".
func Evaluar(expr string) (float64, error) {
	fichas, err := Fichas(expr)
	if err != nil {
		return 0, err
	}
	a := &Analizador{fichas: fichas}
	v, err := a.suma()
	if err != nil {
		return 0, err
	}
	if a.pos != len(a.fichas) {
		return 0, fmt.Errorf("sobra %q al final", a.fichas[a.pos].Valor)
	}
	return v, nil
}

func (a *Analizador) mirar() (Token, bool) {
	if a.pos >= len(a.fichas) {
		return Token{}, false
	}
	return a.fichas[a.pos], true
}

func (a *Analizador) suma() (float64, error) {
	izq, err := a.producto()
	if err != nil {
		return 0, err
	}
	for {
		t, ok := a.mirar()
		if !ok || t.Tipo != "op" || (t.Valor != "+" && t.Valor != "-") {
			return izq, nil
		}
		a.pos++
		der, err := a.producto()
		if err != nil {
			return 0, err
		}
		if t.Valor == "+" {
			izq += der
		} else {
			izq -= der
		}
	}
}

func (a *Analizador) producto() (float64, error) {
	izq, err := a.atomo()
	if err != nil {
		return 0, err
	}
	for {
		t, ok := a.mirar()
		if !ok || t.Tipo != "op" || (t.Valor != "*" && t.Valor != "/") {
			return izq, nil
		}
		a.pos++
		der, err := a.atomo()
		if err != nil {
			return 0, err
		}
		if t.Valor == "*" {
			izq *= der
		} else {
			if der == 0 {
				return 0, ErrDivisionPorCero
			}
			izq /= der
		}
	}
}

func (a *Analizador) atomo() (float64, error) {
	t, ok := a.mirar()
	if !ok {
		return 0, errors.New("la expresión termina antes de tiempo")
	}
	a.pos++
	switch t.Tipo {
	case "num":
		return strconv.ParseFloat(t.Valor, 64)
	case "(":
		v, err := a.suma()
		if err != nil {
			return 0, err
		}
		if c, ok := a.mirar(); !ok || c.Tipo != ")" {
			return 0, errors.New("falta cerrar el paréntesis")
		}
		a.pos++
		return v, nil
	case "op":
		if t.Valor == "-" {
			v, err := a.atomo()
			return -v, err
		}
	}
	return 0, fmt.Errorf("no se esperaba %q", t.Valor)
}
