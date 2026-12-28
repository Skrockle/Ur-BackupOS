package main

import (
	"context"
	"io"

	"ur-backupos/internal/slotimage"
)

func packSlot(ctx context.Context, slot string, w io.Writer) (string, int64, error) {
	return slotimage.Pack(ctx, slot, w)
}

func deltaSlot(ctx context.Context, full, base io.Reader, w io.Writer) (string, error) {
	return slotimage.Delta(ctx, full, base, w)
}
