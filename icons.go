package main

import "github.com/egoist/mygo/ui"

// Material Design icons (nf-md-*) of the Nerd Font, drawn as text.
// icons_test.go checks that the font has every one.
const (
	icDownload = "\U000F01DA" // nf-md-download
	icLink     = "\U000F0337" // nf-md-link
	icFolder   = "\U000F024B" // nf-md-folder
	icFolderOp = "\U000F0770" // nf-md-folder_open
	icClose    = "\U000F0156" // nf-md-close
	icCheck    = "\U000F012C" // nf-md-check
	icAlert    = "\U000F0026" // nf-md-alert
	icRefresh  = "\U000F0450" // nf-md-refresh
	icChevron  = "\U000F0140" // nf-md-chevron_down
	icTrash    = "\U000F09E7" // nf-md-delete_outline
	icCopy     = "\U000F018F" // nf-md-content_copy
	icReturn   = "\U000F0311" // nf-md-keyboard_return
	icSun      = "\U000F0599" // nf-md-weather_sunny
	icMoon     = "\U000F0594" // nf-md-weather_night
)

var allIcons = []string{icDownload, icLink, icFolder, icFolderOp, icClose, icCheck, icAlert, icRefresh, icChevron, icTrash, icCopy, icReturn, icSun, icMoon}

// icon draws a glyph at size, in the color it inherits.
func icon(c *ui.Context, glyph string, size float32) ui.Element {
	return ui.Text(c, glyph).FontSize(size).SingleLine().Unselectable()
}
