package cli

import "ur-backupos/internal/strictjson"

func validateFields(data []byte) error { return strictjson.ValidateFields(data) }
