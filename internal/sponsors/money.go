package sponsors

import (
	"strconv"
	"strings"
)

// Currencies son las monedas que una página puede elegir, con las unidades menores que usa cada una (JPY no tiene centavos).
var Currencies = []string{"USD", "EUR", "GBP", "MXN", "ARS", "CLP", "COP", "PEN", "UYU", "BRL", "CAD", "CHF", "JPY", "AUD"}

var zeroDecimals = map[string]bool{"CLP": true, "JPY": true}

// MaxMinor es el tope de un compromiso, en unidades menores (un millón de unidades enteras con dos decimales).
const MaxMinor = 100_000_000

// ValidCurrency dice si es una de las monedas admitidas.
func ValidCurrency(c string) bool {
	for _, x := range Currencies {
		if x == c {
			return true
		}
	}
	return false
}

func exponent(currency string) int {
	if zeroDecimals[currency] {
		return 0
	}
	return 2
}

// ParseAmount lee un monto escrito por una persona («12», «12.5», «12,50») en unidades menores de la moneda. No admite
// separador de miles ni más decimales de los que tiene la moneda.
func ParseAmount(s, currency string) (int64, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", "."))
	if s == "" || strings.Count(s, ".") > 1 || strings.ContainsAny(s, "+-eE ") {
		return 0, ErrAmount
	}
	whole, frac, _ := strings.Cut(s, ".")
	exp := exponent(currency)
	if len(frac) > exp || (whole == "" && frac == "") {
		return 0, ErrAmount
	}
	for len(frac) < exp {
		frac += "0"
	}
	n, err := strconv.ParseInt(whole+frac, 10, 64)
	if err != nil || n <= 0 || n > MaxMinor {
		return 0, ErrAmount
	}
	return n, nil
}

// FormatAmount escribe un monto en unidades menores como «12,50 USD» (coma decimal, sin separador de miles).
func FormatAmount(minor int64, currency string) string {
	exp := exponent(currency)
	if exp == 0 {
		return strconv.FormatInt(minor, 10) + " " + currency
	}
	whole, frac := minor/100, minor%100
	f := strconv.FormatInt(frac, 10)
	if len(f) < 2 {
		f = "0" + f
	}
	return strconv.FormatInt(whole, 10) + "," + f + " " + currency
}

// InputAmount es el monto como se escribe en un campo de formulario («12,50» o «1500»), sin la moneda.
func InputAmount(minor int64, currency string) string {
	s := FormatAmount(minor, currency)
	return s[:strings.LastIndexByte(s, ' ')]
}
