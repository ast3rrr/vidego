package main

import (
	"image"

	tea "charm.land/bubbletea/v2"
)

// picture is the video's thumbnail and how it is on screen.
type picture struct {
	mode imageMode
	seq  int         // the fetch the picture belongs to
	img  image.Image // nil until it came, or when there is none

	// Kitty: the image the terminal holds, and the cells it was sent for.
	counter            int
	id                 int  // 0 when none was sent
	sentCols, sentRows int  // the box it was sent for
	ready              bool // the terminal has it: placeholders may show

	// Half blocks: the last drawing.
	blocks                 []string
	blocksCols, blocksRows int
	blocksFor              image.Image
}

// thumbBox is the size in cells of the picture, and whether it stands above
// the video's text (a narrow terminal) rather than beside it.
func (m *model) thumbBox() (cols, rows int, stacked bool) {
	room := max(m.w-2, 0)
	var maxCols, maxRows int
	if room >= 62 {
		maxCols, maxRows = min(max(room/3, 18), 36), 12
	} else {
		maxCols, maxRows, stacked = min(room, 32), 9, true
	}
	iw, ih := 16, 9
	if img := m.pic.img; img != nil {
		iw, ih = img.Bounds().Dx(), img.Bounds().Dy()
	}
	cols, rows = fitCells(iw, ih, maxCols, maxRows)
	return cols, rows, stacked
}

// syncPicture makes the terminal hold the picture at the size on screen. In
// kitty mode that sends it again when the box changed; half blocks need
// nothing sent.
func (m *model) syncPicture() tea.Cmd {
	pc := &m.pic
	if pc.mode != imagesKitty || m.w == 0 {
		return nil
	}
	if pc.img == nil || m.p == nil {
		return m.dropPicture()
	}
	cols, rows, _ := m.thumbBox()
	if pc.id != 0 && pc.sentCols == cols && pc.sentRows == rows {
		return nil
	}
	old := pc.id
	pc.counter++
	pc.id, pc.sentCols, pc.sentRows, pc.ready = kittyID(pc.counter), cols, rows, false
	seq := ""
	if old != 0 {
		seq = kittyDelete(old)
	}
	// The placeholders wait until the picture is written, so that the
	// terminal never meets one it has no image for.
	id := pc.id
	return tea.Sequence(tea.Raw(seq+kittySend(pc.img, id, cols, rows)), func() tea.Msg { return pictureSentMsg{id} })
}

// pictureSentMsg says the picture was written to the terminal.
type pictureSentMsg struct{ id int }

// dropPicture forgets the picture and frees it in the terminal.
func (m *model) dropPicture() tea.Cmd {
	pc := &m.pic
	pc.img, pc.blocks, pc.blocksFor = nil, nil, nil
	if pc.id == 0 {
		return nil
	}
	id := pc.id
	pc.id, pc.ready = 0, false
	return tea.Raw(kittyDelete(id))
}

// gotPicture takes the thumbnail when it comes.
func (m *model) gotPicture(msg thumbMsg) tea.Cmd {
	if msg.seq != m.pic.seq || msg.img == nil {
		return nil
	}
	m.pic.img = msg.img
	return m.syncPicture()
}

// pictureLines is the picture as rows of text cols wide, or nil while there
// is none to show.
func (m *model) pictureLines(cols, rows int) []string {
	pc := &m.pic
	if pc.img == nil {
		return nil
	}
	switch pc.mode {
	case imagesKitty:
		if pc.ready && pc.sentCols == cols && pc.sentRows == rows {
			return kittyCells(pc.id, cols, rows)
		}
	case imagesHalfBlocks:
		if pc.blocksFor != pc.img || pc.blocksCols != cols || pc.blocksRows != rows {
			pc.blocks, pc.blocksFor, pc.blocksCols, pc.blocksRows = halfBlocks(pc.img, cols, rows), pc.img, cols, rows
		}
		return pc.blocks
	}
	return nil
}
