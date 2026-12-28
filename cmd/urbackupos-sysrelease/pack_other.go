//go:build !linux

package main

import (
	"context"
	"errors"
	"io"
)

func packSlot(context.Context, string, io.Writer) (string, int64, error) {
	return "", 0, errors.New("packing a slot requires Linux")
}

func deltaSlot(context.Context, io.Reader, io.Reader, io.Writer) (string, error) {
	return "", errors.New("small packages are made on Linux")
}
