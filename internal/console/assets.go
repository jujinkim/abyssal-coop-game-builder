package console

import (
	"embed"
	"io/fs"
)

//go:embed all:dist all:bundle
var assets embed.FS

func UI() fs.FS                          { ui, _ := fs.Sub(assets, "dist"); return ui }
func Bundle(file string) ([]byte, error) { return assets.ReadFile("bundle/" + file) }
