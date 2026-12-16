// Package web embeds the Vite application in the CatDori binary.
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:dist
var files embed.FS

func Handler() http.Handler {
	ui, err := fs.Sub(files, "dist")
	if err != nil {
		panic(err)
	}
	return http.FileServerFS(ui)
}
