// Package identifiers defines the common bounded metadata ID syntax.
package identifiers

func Valid(id string) bool {
	if len(id) < 1 || len(id) > 64 {
		return false
	}
	for i, ch := range []byte(id) {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			continue
		}
		if i == 0 || (ch != '-' && ch != '_') {
			return false
		}
	}
	return true
}
