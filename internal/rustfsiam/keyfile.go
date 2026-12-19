package rustfsiam

import (
	"bytes"
	"errors"

	"ur-backupos/internal/privatefs"
)

// ReadKeyFile reads an owner-only two-line engine key file (the format the
// storage observer uses too): access key, then secret key, each optionally written as name=value.
func ReadKeyFile(path string) ([]byte, []byte, error) {
	reject := errors.New("maintenance key file unreadable")
	data, err := privatefs.ReadPrivate(path, 4<<10)
	if err != nil {
		return nil, nil, reject
	}
	defer clear(data)
	var values [][]byte
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		if i := bytes.IndexByte(line, '='); i >= 0 {
			line = bytes.TrimSpace(line[i+1:])
		}
		values = append(values, append([]byte(nil), line...))
	}
	if len(values) != 2 || len(values[0]) < 3 || len(values[1]) < 8 || len(values[0]) > 128 || len(values[1]) > 128 {
		for _, v := range values {
			clear(v)
		}
		return nil, nil, reject
	}
	return values[0], values[1], nil
}
