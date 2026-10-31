//go:build !linux || !amd64

package restic

import (
	"context"
	"io"
	"os"
)

type restoreTargetState struct{}

func clearRestoreTargetScratch(*restoreTargetState) {}

func inspectRestoreTarget(context.Context, *os.Root, *restoreCatalog) (*restoreTargetState, error) {
	return nil, ErrUnavailable
}
func compareRestoreFile(context.Context, *os.Root, string, nativeTreeNode, io.Reader, *restoreTargetState) (string, error) {
	return "", ErrUnavailable
}
func normalizeRestoreTargetTimes(context.Context, *os.Root, *restoreCatalog, *restoreTargetState) error {
	return ErrUnavailable
}
func checkRestoreTargetStable(context.Context, *os.Root, *restoreCatalog, *restoreTargetState) error {
	return ErrUnavailable
}
