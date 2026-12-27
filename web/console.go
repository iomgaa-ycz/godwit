//go:build console

package web

import (
	"embed"
	"fmt"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

//go:embed dist/index.html
var index []byte

func Assets() (fs.FS, []byte, error) {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		return nil, nil, fmt.Errorf("console assets: %w", err)
	}
	return sub, index, nil
}
