//go:build dev

package web

import "io/fs"

func FS() fs.FS { return nil }
