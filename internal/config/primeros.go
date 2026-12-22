package config

// PublicTLS dice si la dirección pública sirve para otras máquinas y va cifrada: https, fuera del modo de desarrollo y sin
// apuntar a la propia máquina.
func (c Config) PublicTLS() bool { return c.Secure() && !loopbackURL(c.BaseURL) }
