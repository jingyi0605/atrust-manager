//go:build !nowails

package main

import (
	"context"
	"os"

	"atrust-manager/backend"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

func main() {
	if len(os.Args) > 1 && shouldRunCLI(os.Args[1:]) {
		os.Exit(runCLI(os.Args[1:]))
	}

	app := backend.NewApp()
	// Expose local control API so CLI / Agents can inspect and control the live GUI instance.
	srv, _ := startControlServerBackground(app, controlAddrFromEnv())

	err := wails.Run(&options.App{
		Title:            "aTrust Manager",
		Width:            1180,
		Height:           760,
		MinWidth:         960,
		MinHeight:        620,
		DisableResize:    false,
		Frameless:        false,
		BackgroundColour: &options.RGBA{R: 15, G: 23, B: 42, A: 1},
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        app.Startup,
		OnBeforeClose: func(ctx context.Context) bool {
			if srv != nil {
				_ = srv.Close()
			}
			return app.BeforeClose(ctx)
		},
		Bind: []interface{}{app},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			DisableWindowIcon:    false,
		},
	})
	if err != nil {
		println("Error:", err.Error())
	}
}
