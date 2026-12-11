//go:build !embedweb

package web

import (
	"io/fs"
	"os"
)

func DistFS(dir string) fs.FS {
	if dir == "" {
		dir = "./web/dist"
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil
	}
	return os.DirFS(dir)
}
