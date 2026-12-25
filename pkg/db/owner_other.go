//go:build !unix

package db

import "os"

// Platforms without Unix ownership metadata keep databases in the data folder.
func ownedByCurrentUser(_ os.FileInfo) bool {
	return true
}
