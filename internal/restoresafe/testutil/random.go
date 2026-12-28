package testutil

// RandomText returns n bytes that don't compress, the same ones on every
// call, for backups that need several parts.
func RandomText(n int) string {
	b := make([]byte, n)
	x := uint32(1)
	for i := range b {
		x ^= x << 13
		x ^= x >> 17
		x ^= x << 5
		b[i] = byte(x)
	}
	return string(b)
}
