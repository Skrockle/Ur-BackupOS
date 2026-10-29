package restic

import (
	"bytes"
	"encoding/json"
	"ur-backupos/internal/strictjson"
)

// progressOutput consumes arbitrarily many bounded status lines while retaining
// only the single final summary. Long jobs must not accumulate progress logs.
type progressOutput struct {
	line, summary  []byte
	found, invalid bool
	cancel         func()
}

func (p *progressOutput) reject() error {
	p.invalid = true
	if p.cancel != nil {
		p.cancel()
	}
	return ErrProtocol
}
func (p *progressOutput) consume() error {
	line := bytes.TrimSpace(p.line)
	p.line = p.line[:0]
	if len(line) == 0 {
		return nil
	}
	if p.found || strictjson.ValidateFields(line) != nil {
		return p.reject()
	}
	var envelope struct {
		MessageType string `json:"message_type"`
	}
	if json.Unmarshal(line, &envelope) != nil {
		return p.reject()
	}
	switch envelope.MessageType {
	case "status", "verbose_status":
		return nil
	case "summary":
		p.summary = append(append([]byte(nil), line...), '\n')
		p.found = true
		return nil
	default:
		return p.reject()
	}
}
func (p *progressOutput) Write(data []byte) (int, error) {
	if p.invalid {
		return 0, ErrProtocol
	}
	original := len(data)
	for len(data) > 0 {
		end := bytes.IndexByte(data, '\n')
		if end < 0 {
			end = len(data)
		}
		if len(p.line)+end > 64<<10 {
			return 0, p.reject()
		}
		p.line = append(p.line, data[:end]...)
		if end == len(data) {
			return original, nil
		}
		if err := p.consume(); err != nil {
			return 0, err
		}
		data = data[end+1:]
	}
	return original, nil
}
func (p *progressOutput) finish() error {
	if p.invalid {
		return ErrProtocol
	}
	if len(p.line) > 0 {
		return p.consume()
	}
	return nil
}
