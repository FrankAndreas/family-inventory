// Package filestest lets tests look inside the processing of an upload.
package filestest

import "github.com/frankandreas/family-inventory/backend/internal/files"

// WhilePreparing runs f inside every files.Prepare from now on, until the returned restore.
func WhilePreparing(f func()) (restore func()) {
	before := files.WhilePreparing
	files.WhilePreparing = f
	return func() { files.WhilePreparing = before }
}
