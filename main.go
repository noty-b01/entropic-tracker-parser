// Entropic Parser is the Open Source local desktop companion for Entropic Tracker.
// It hosts up to 3 transparent always-on-top Wails overlays (1 primary + 2
// on-demand satellites via --hud-slot=2/3), tails Entropia Universe's chat.log
// locally, watches whitelisted weapon hotkeys, and bridges everything strictly
// over 127.0.0.1.
package main

import (
	"embed"
	"flag"
	"log"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

// AppVersion is the single source of truth for the Parser desktop version.
const AppVersion = "0.1.3"

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	slotFlag := flag.Int("hud-slot", 1, "HUD overlay slot (1=primary, 2-3=secondary satellite)")
	flag.Parse()

	slot := *slotFlag
	if slot < 1 || slot > 3 {
		slot = 1
	}

	app := NewApp(slot)
	initW, initH := 460, 260
	if slot > 1 {
		initW, initH = 340, 160
	}

	err := wails.Run(&options.App{
		Title:            WindowTitleForSlot(slot),
		Width:            initW,
		Height:           initH,
		MinWidth:         180,
		MinHeight:        80,
		Frameless:        true,
		AlwaysOnTop:      true,
		BackgroundColour: &options.RGBA{R: 0, G: 0, B: 0, A: 0},
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		OnStartup:  app.startup,
		OnShutdown: app.shutdown,
		Bind: []interface{}{
			app,
		},
		Windows: &windows.Options{
			WebviewIsTransparent:              true,
			WindowIsTranslucent:               true,
			BackdropType:                      windows.None,
			DisableFramelessWindowDecorations: true,
			Theme:                             windows.Dark,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
