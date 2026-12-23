package vbase

func FirstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
