package strictjson

import (
	"bytes"
	"encoding/json"
)

// Decode applies shared duplicate/name/depth checks and rejects unknown fields.
// Callers must bound the input before passing it here.
func Decode(data []byte, destination any) error {
	if err := ValidateFields(data); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(destination)
}
