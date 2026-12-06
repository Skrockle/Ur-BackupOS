//go:build windows

package agentprov

import (
	"context"
	"errors"
)

func realEngine(context.Context, string, []string, []byte) ([]byte, error) {
	return nil, errors.New("agent provisioning is not available on this platform")
}
