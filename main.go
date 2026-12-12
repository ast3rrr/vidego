package main

import (
	"log"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/plugins/updater/native"
	"github.com/egoist/mygo/ui"

	"github.com/ast3rrr/vidego/internal/core"
)

func main() {
	// Updates come signed from the GitHub releases of ast3rrr/vidego (see
	// "updates" in mygo.json): a check 10 s after launch and then daily,
	// with a native window that shows the notes and installs.
	mygo.Use(native.Plugin)
	var be *core.Backend
	mygo.App.WhenReady(func() {
		data, _ := mygo.App.Path(mygo.PathUserData)
		be = core.New(core.Options{Data: data, Prune: true, Logf: log.Printf})
		opts := appOptions{}
		var prefsPath string
		if d, err := mygo.App.Path(mygo.PathDownloads); err == nil {
			opts.Dir = d
		}
		if d, err := mygo.App.Path(mygo.PathUserData); err == nil {
			prefsPath = filepath.Join(d, "settings.json")
			opts.Prefs = loadPrefs(prefsPath)
		}
		a := newApp(be, opts)
		a.reveal = mygo.Shell.ShowItemInFolder
		if prefsPath != "" {
			a.savePrefs = func(p prefs) { writePrefs(prefsPath, p) }
		}
		a.themeSource = func(t string) { mygo.Theme.SetSource(mygo.ThemeSource(t)) }
		if t := opts.Prefs.Theme; t != "" {
			a.themeSource(t)
		}
		a.version = "v" + mygo.App.Version()
		a.checkUpdates = updater.CheckForUpdates
		if runtime.GOOS == "darwin" {
			mygo.App.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
				{Label: "Vidego", Submenu: []*mygo.MenuItem{
					{Role: mygo.RoleAbout},
					updater.MenuItem(),
					mygo.Separator(),
					{Role: mygo.RoleServices},
					mygo.Separator(),
					{Role: mygo.RoleHide},
					{Role: mygo.RoleHideOthers},
					{Role: mygo.RoleUnhide},
					mygo.Separator(),
					{Role: mygo.RoleQuit},
				}},
				{Role: mygo.RoleEditMenu},
				{Role: mygo.RoleWindowMenu},
			}))
		}
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:     "Vidego",
			Width:     1040,
			Height:    700,
			MinWidth:  820,
			MinHeight: 560,
			StateKey:  "main-v2",
			// The view draws the title bar (see topBar). The system keeps
			// the window controls: the traffic lights, inset to sit in the
			// 40 px bar, on macOS; the window buttons in a 40 px band at the
			// right on Windows and Linux. The bar drags the window.
			TitleBarStyle:        mygo.TitleBarHidden,
			TitleBarHeight:       barH,
			TrafficLightPosition: &mygo.Point{X: 14, Y: 13},
			BackgroundColor:      "light-dark(#F5F5F5, #121212)",
			Content:              ui.View(a.view),
		})
		a.update = win.Update
		updater.OnChange(func() {
			v := updater.AvailableVersion()
			if v != "" && v[0] != 'v' {
				v = "v" + v
			}
			win.Update(func() { a.newVersion = v })
		})
		a.pickFolder = func(current string, done func(string)) {
			go func() { // the dialog blocks until the user answers
				paths, _ := mygo.Dialog.Open(mygo.OpenDialogOptions{
					Parent: win, Title: "Choose a folder", Directory: true,
					DefaultPath: current, CreateDirectories: true,
				})
				if len(paths) > 0 {
					done(paths[0])
				} else {
					done("")
				}
			}()
		}
		win.OnFocus(func() {
			// Back from a terminal: look for the tools again, and for a link.
			win.Update(a.onFocus)
			if a.url == "" {
				if text := mygo.Clipboard.ReadText(); text != "" {
					win.Update(func() { a.offerClipboard(text) })
				}
			}
		})
	})
	err := mygo.App.Run()
	if be != nil {
		be.Close()
	}
	if err != nil {
		log.Fatal(err)
	}
}
