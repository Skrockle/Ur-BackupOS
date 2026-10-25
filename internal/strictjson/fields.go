// Package strictjson provides the shared input rules for our JSON contracts.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// ValidateFields rejects duplicate keys before encoding/json can overwrite them.
// Canonical lower_snake_case keys also exclude case-insensitive field aliases.
func ValidateFields(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := consumeValue(decoder, 0); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("JSON input must contain exactly one value")
	}
	return nil
}

func consumeValue(decoder *json.Decoder, depth int) error {
	if depth > 64 {
		return errors.New("JSON nesting exceeds 64 levels")
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, container := token.(json.Delim)
	if !container {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]bool)
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			name, ok := token.(string)
			if !ok || name == "" {
				return errors.New("invalid JSON field name")
			}
			for _, ch := range name {
				if ch != '_' && (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
					return fmt.Errorf("JSON field must use lower_snake_case: %q", name)
				}
			}
			if seen[name] {
				return fmt.Errorf("duplicate JSON field: %q", name)
			}
			seen[name] = true
			if err := consumeValue(decoder, depth+1); err != nil {
				return err
			}
		}
	case '[':
		for decoder.More() {
			if err := consumeValue(decoder, depth+1); err != nil {
				return err
			}
		}
	default:
		return errors.New("unexpected closing JSON delimiter")
	}
	_, err = decoder.Token()
	return err
}
