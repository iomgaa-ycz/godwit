//go:build !console

package web

import (
	"embed"
	"fmt"
	"io/fs"
)

//go:embed placeholder/index.html
var placeholder embed.FS

//go:embed placeholder/index.html
var index []byte

func Assets() (fs.FS, []byte, error) {
	sub, err := fs.Sub(placeholder, "placeholder")
	if err != nil {
		return nil, nil, fmt.Errorf("console placeholder: %w", err)
	}
	return sub, index, nil
}
