//go:build !linux && !darwin

package privatefs

import (
	"errors"
	"os"
)

func Supported() bool                   { return false }
func TrustedDirectory(os.FileInfo) bool { return false }
func PrivateOwned(os.FileInfo) bool     { return false }
func DirectoryIdentity(os.FileInfo) (string, error) {
	return "", errors.New("native directory identity unqualified")
}
func openFile(*os.Root, string, int) (*os.File, error) {
	return nil, errors.New("native private files unqualified")
}
func Lock(*os.Root, string) (*os.File, error) {
	return nil, errors.New("native private locks unqualified")
}
