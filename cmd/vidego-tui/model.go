package main

import (
	"context"
	"fmt"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/ast3rrr/vidego/internal/engine"
	"github.com/ast3rrr/vidego/internal/media"
	"github.com/ast3rrr/vidego/internal/source"
)

// section is a part of the form that Tab visits. A new part (the metadata
// editor, say) is a constant here and an entry in sections() and
// sectionSpecs; nothing else walks the list.
type section int

const (
	secLink section = iota
	secMode
	secVideo
	secAudio
	secContainer
	secCodec
	secMeta
	secName
	secFolder
	secDownload
	secJobs
)

// Messages the model sends itself from commands and other goroutines.
type (
	probeMsg struct {
		seq  int
		prov source.Provider
		info *media.Info
		err  error
	}
	thumbMsg struct {
		seq int
		img image.Image
	}
	jobMsg struct {
		j  *job
		st engine.Status
	}
	installProgressMsg struct {
		seq int
		p   setupProgress
	}
	installDoneMsg struct {
		seq      int
		err      error
		canceled bool
	}
	updateMsg struct{ tag string } // a newer release is out
	tickMsg   time.Time
)

// options are what main gives the model.
type options struct {
	Version string        // "dev" or "1.2.3"
	URL     string        // fetched at once when not empty
	Images  imageMode     // how to draw the picture
	Dir     string        // default download folder
	Prefs   prefs         // saved choices
	Save    func(prefs)   // remembers choices; nil in tests
	HTTP    *http.Client  // for the picture; nil means a default one
	Updates func() string // looks for a newer release; nil to skip it
	Dark    bool          // the background is dark, until the terminal says
}

// model is the program's state.
type model struct {
	be   backend
	opts options
	// send delivers a message from another goroutine; main sets it to the
	// program's Send, tests to a queue.
	send func(tea.Msg)

	w, h int
	pal  palette

	tools toolset

	// What has focus, and within it which row and chip.
	focus  section
	sub    int // the row of the focused section
	cursor int // the chip under the cursor in that row

	url, name, dir textinput.Model

	// Fetching.
	probing   bool
	probeSeq  int
	probeURL  string
	cancelPrb context.CancelFunc
	fetchErr  string

	prov source.Provider
	p    *picker
	meta string // "jawed · 0:19 · youtube"
	pic  picture

	jobs []*job  // newest first
	sel  *job    // the download the keyboard is on in the drawer
	back section // where Esc returns to from the drawer

	// loaded is the link the shown video was fetched from.
	loaded string
	// ask is the question asked before downloading again what was
	// downloaded with the very same options in this run.
	ask    bool
	askMsg string

	set  setup
	help bool
	// confirm is the question asked before quitting with downloads running.
	confirm bool
	flash   string // a reason or an error, shown above the keys

	newVersion string // a newer release, "v1.2.3"

	scroll    int
	follow    bool // keep the focused section in view
	frame     int  // spinner frame
	tickEvery time.Duration
	ticking   bool

	// What the last View laid out, for the mouse.
	tagIn    [8]textinput.Model   // one per media.Field
	chIn     [][2]textinput.Model // start and title of each chapter
	metaEdit int                  // 0: the chapter row has the keys; 1, 2: its start or title is edited
	inStyles textinput.Styles
	hits     []hit
	secY     map[section][2]int
	bodyTop  int // the screen row the body starts at
	bodyH    int
	spot     imgSpot // where the body leaves room for the picture
	fw       int     // the form's width: the screen's, less the drawer's
	drawerX  int     // the drawer's first column, 0 when it is not beside the form
	dhits    []hit   // what reacts to clicks in the drawer: x from the screen's left, y from the body's top
	dimgs    []tea.Image
}

func newModel(be backend, o options) *model {
	if o.HTTP == nil {
		o.HTTP = &http.Client{Timeout: 20 * time.Second}
	}
	m := &model{be: be, opts: o, send: func(tea.Msg) {}, follow: true, tickEvery: 120 * time.Millisecond}
	m.pic.mode = o.Images
	m.url, m.name, m.dir = textinput.New(), textinput.New(), textinput.New()
	for i := range m.tagIn {
		m.tagIn[i] = newField()
	}
	for _, in := range m.allInputs() {
		in.Prompt = ""
	}
	for _, f := range media.Fields() {
		m.tagIn[f].Placeholder = map[media.Field]string{media.TagYear: "2024", media.TagTrack: "3 or 3/12"}[f]
	}
	m.url.Placeholder = "Paste a YouTube link"
	m.name.Placeholder = "File name"
	m.dir.Placeholder = "Folder"
	m.dir.SetValue(tilde(o.Dir))
	if d := o.Prefs.Dir; d != "" {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			m.dir.SetValue(tilde(d))
		}
	}
	m.setDark(o.Dark)
	m.checkTools()
	return m
}

func (m *model) setDark(dark bool) {
	m.pal = newPalette(dark)
	st := textinput.DefaultStyles(dark)
	for _, s := range []*textinput.StyleState{&st.Focused, &st.Blurred} {
		s.Text = m.pal.text().Background(m.pal.chip)
		s.Placeholder = m.pal.faint().Background(m.pal.chip)
		s.Prompt = s.Text
	}
	st.Cursor.Color = m.pal.accent
	m.inStyles = st
	for _, in := range m.allInputs() {
		in.SetStyles(st)
	}
}

// Init starts the model: the terminal's colors, the update check and, when
// a link came with the command, the fetch.
func (m *model) Init() tea.Cmd {
	cmds := []tea.Cmd{tea.RequestBackgroundColor}
	if m.pic.mode != imagesNone {
		cmds = append(cmds, tea.RequestImageSupport) // the cell size, which shapes the picture's box
	}
	if m.opts.Updates != nil {
		cmds = append(cmds, func() tea.Msg {
			if tag := m.opts.Updates(); tag != "" {
				return updateMsg{tag}
			}
			return nil
		})
	}
	if u := strings.TrimSpace(m.opts.URL); u != "" {
		m.url.SetValue(u)
	}
	cmds = append(cmds, m.refocus())
	if m.url.Value() != "" && m.tools.YTDLP {
		cmds = append(cmds, m.fetch())
	}
	return tea.Batch(cmds...)
}

// checkTools looks for yt-dlp and ffmpeg again.
func (m *model) checkTools() {
	m.tools = m.be.Check()
	m.refreshHints()
	if m.p != nil {
		m.p.setFFmpeg(m.tools.FFmpeg)
	}
}

// sections lists the parts of the form on screen, in Tab order.
func (m *model) sections() []section {
	if !m.tools.YTDLP || m.set.open {
		return nil
	}
	out := []section{secLink}
	if m.p != nil {
		out = append(out, secMode)
		if m.p.f.mode.WantsVideo() {
			out = append(out, secVideo)
		}
		if m.p.f.mode.WantsAudio() && !m.p.ownAud {
			out = append(out, secAudio)
		}
		out = append(out, secContainer, secCodec, secMeta, secName, secFolder, secDownload)
	}
	if len(m.jobs) > 0 {
		out = append(out, secJobs)
	}
	return out
}

// isText reports whether the keys go to a text field now.
func (m *model) isText(section) bool { return m.active() != nil }

// active is the text field that has the keyboard, nil when none has.
func (m *model) active() *textinput.Model {
	switch m.focus {
	case secLink:
		return &m.url
	case secName:
		return &m.name
	case secFolder:
		return &m.dir
	case secMeta:
		return m.metaInput()
	}
	return nil
}

// allInputs is every text field there is.
func (m *model) allInputs() []*textinput.Model {
	ins := []*textinput.Model{&m.url, &m.name, &m.dir}
	for i := range m.tagIn {
		ins = append(ins, &m.tagIn[i])
	}
	for i := range m.chIn {
		ins = append(ins, &m.chIn[i][0], &m.chIn[i][1])
	}
	return ins
}

// refocus puts the keyboard where m.focus is: the focused text field gets
// the cursor, the others lose it. It also repairs a focus on a section that
// went away.
func (m *model) refocus() tea.Cmd {
	secs := m.sections()
	ok := false
	for _, s := range secs {
		ok = ok || s == m.focus
	}
	if !ok && len(secs) > 0 {
		m.focus = secs[0]
	}
	var cmd tea.Cmd
	m.clampMeta()
	act := m.active()
	for _, in := range m.allInputs() {
		if in == act && m.tools.YTDLP && !m.set.open && !m.help {
			cmd = in.Focus()
		} else {
			in.Blur()
		}
	}
	m.syncCursor()
	m.follow = true
	return cmd
}

// moveFocus goes d sections on (d is 1 or -1).
func (m *model) moveFocus(d int) tea.Cmd {
	secs := m.sections()
	for i, s := range secs {
		if s == m.focus {
			if i+d < 0 || i+d >= len(secs) {
				return nil
			}
			m.focus, m.sub, m.metaEdit = secs[i+d], 0, 0
			if d < 0 {
				m.sub = max(len(m.rows(m.focus))-1, 0)
				if m.focus == secMeta {
					m.sub = max(len(m.metaItems())-1, 0)
				}
			}
			return m.refocus()
		}
	}
	return m.refocus()
}

func (m *model) setFocus(s section) tea.Cmd {
	if m.focus != s {
		m.focus, m.sub = s, 0
	}
	return m.refocus()
}

// Update handles a message.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil
	case tea.ImageSupportMsg:
		m.pic.cellW, m.pic.cellH = msg.CellWidth, msg.CellHeight
		return m, nil
	case tea.BackgroundColorMsg:
		m.setDark(msg.IsDark())
		return m, nil
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.MouseClickMsg:
		return m, m.click(msg.Mouse())
	case tea.MouseWheelMsg:
		switch msg.Mouse().Button {
		case tea.MouseWheelUp:
			m.scrollBy(-3)
		case tea.MouseWheelDown:
			m.scrollBy(3)
		}
		return m, nil
	case tea.PasteMsg:
		return m, m.paste(msg)
	case probeMsg:
		return m, m.probed(msg)
	case thumbMsg:
		m.gotPicture(msg)
		return m, nil
	case jobMsg:
		msg.j.apply(msg.st)
		return m, nil
	case installProgressMsg:
		m.installProgress(msg)
		return m, nil
	case installDoneMsg:
		return m, m.installDone(msg)
	case updateMsg:
		m.newVersion = msg.tag
		return m, nil
	case tickMsg:
		m.ticking = false
		m.frame++
		return m, m.tick()
	}
	// Anything else (the cursor's blinking) belongs to the focused field.
	if in := m.active(); in != nil && !m.set.open {
		var cmd tea.Cmd
		*in, cmd = in.Update(msg)
		return m, cmd
	}
	return m, nil
}

// animating reports whether something on screen moves and needs ticks.
func (m *model) animating() bool {
	if m.probing || m.set.running {
		return true
	}
	for _, j := range m.jobs {
		if j.running() {
			return true
		}
	}
	return false
}

// tick asks for the next animation frame while something moves.
func (m *model) tick() tea.Cmd {
	if m.ticking || !m.animating() {
		return nil
	}
	m.ticking = true
	return tea.Tick(m.tickEvery, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// fetch probes the link in the background; a new call abandons the last.
func (m *model) fetch() tea.Cmd {
	url := strings.TrimSpace(m.url.Value())
	if url == "" || !m.tools.YTDLP || (m.probing && url == m.probeURL) {
		return nil
	}
	if !m.probing && m.p != nil && (url == m.loaded || url == m.p.info.URL) {
		m.flash = "This video is already loaded."
		return nil
	}
	if m.cancelPrb != nil {
		m.cancelPrb()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancelPrb = cancel
	m.probeSeq++
	seq := m.probeSeq
	m.probing, m.fetchErr, m.probeURL, m.flash = true, "", url, ""
	be := m.be
	probe := func() tea.Msg {
		p, info, err := be.Probe(ctx, url)
		// Reading yt-dlp's JSON (a megabyte or two) leaves garbage the
		// runtime would otherwise keep mapped while the program sits idle.
		debug.FreeOSMemory()
		return probeMsg{seq: seq, prov: p, info: info, err: err}
	}
	return tea.Batch(probe, m.tick())
}

// cancelProbe abandons the fetch in flight; what was shown before stays.
func (m *model) cancelProbe() {
	if !m.probing {
		return
	}
	if m.cancelPrb != nil {
		m.cancelPrb()
		m.cancelPrb = nil
	}
	m.probeSeq++
	m.probing = false
}

// probed shows a probed video.
func (m *model) probed(msg probeMsg) tea.Cmd {
	if msg.seq != m.probeSeq {
		return nil // a newer fetch replaced this one
	}
	m.probing = false
	if m.cancelPrb != nil {
		m.cancelPrb()
		m.cancelPrb = nil
	}
	if msg.err != nil {
		m.fetchErr = msg.err.Error()
		return nil
	}
	m.loaded = m.probeURL
	m.load(msg.prov, msg.info)
	m.pic.img = nil
	cmds := []tea.Cmd{m.setFocus(secDownload)}
	if u := msg.info.Thumbnail; u != "" && m.pic.mode != imagesNone {
		m.pic.seq++
		seq, hc := m.pic.seq, m.opts.HTTP
		cmds = append(cmds, func() tea.Msg {
			img, err := fetchImage(context.Background(), hc, u)
			if err != nil {
				return thumbMsg{seq: seq}
			}
			return thumbMsg{seq: seq, img: img}
		})
	}
	return tea.Batch(cmds...)
}

// load shows a probed video: choices, defaults, and the saved preferences.
func (m *model) load(p source.Provider, info *media.Info) {
	m.prov = p
	meta := info.Uploader
	if info.Duration > 0 {
		if meta != "" {
			meta += " · "
		}
		meta += fmtDuration(info.Duration)
	}
	if info.Source != "" {
		if meta != "" {
			meta += " · "
		}
		meta += info.Source
	}
	m.meta = meta
	m.p = newPicker(info, m.tools.FFmpeg, "Press i to see how to install ffmpeg.", expandTilde(m.dir.Value()), m.opts.Prefs)
	m.name.SetValue(m.p.name)
	m.syncMetaInputs()
	m.sub = 0
	m.flash = ""
}

func fmtDuration(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	if h := s / 3600; h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// paste takes pasted text: a text field gets it, and a link pasted while
// the keyboard is elsewhere is fetched.
func (m *model) paste(msg tea.PasteMsg) tea.Cmd {
	if in := m.active(); in != nil && !m.set.open {
		var cmd tea.Cmd
		*in, cmd = in.Update(msg)
		m.formChanged(m.focus)
		return cmd
	}
	text := strings.TrimSpace(msg.Content)
	if m.tools.YTDLP && !m.set.open && !m.help && len(text) < 300 && !strings.ContainsAny(text, " \n") && strings.Contains(text, "://") {
		m.url.SetValue(text)
		return tea.Batch(m.setFocus(secLink), m.fetch())
	}
	return nil
}

// formChanged reads a text field into the form after it changed.
func (m *model) formChanged(s section) {
	if m.p == nil {
		return
	}
	switch s {
	case secName:
		m.p.name = strings.TrimSpace(m.name.Value())
		m.p.revalidate()
	case secFolder:
		m.p.dir = expandTilde(m.dir.Value())
		m.p.revalidate()
	case secMeta:
		m.readMeta()
		m.p.revalidate()
	}
}

// save remembers the choices.
func (m *model) save() {
	if m.p == nil {
		return
	}
	pr := m.p.prefs()
	if pr != m.opts.Prefs {
		m.opts.Prefs = pr
		if m.opts.Save != nil {
			m.opts.Save(pr)
		}
	}
}

// download submits the form to the backend.
func (m *model) download() tea.Cmd {
	p := m.p
	switch {
	case p == nil || !m.tools.YTDLP:
		return nil
	case p.planErr != "":
		m.flash = p.planErr
		return nil
	case p.needFF:
		m.flash = p.ffWhy
		return nil
	}
	switch running, done := m.dup(); {
	case running:
		m.flash = dupRunningMsg
		return nil
	case done:
		m.ask = true
		m.askMsg = "You already downloaded \"" + p.info.Title + "\" with these options in this session. Download it again?"
		return nil
	}
	return m.startDownload()
}

// dupRunningMsg says why Download does nothing while the same download runs.
const dupRunningMsg = "This download is already running with these options."

// dup reports whether the form's download is running already, or was
// done already in this run.
func (m *model) dup() (running, done bool) {
	if m.p == nil {
		return false, false
	}
	key := m.p.cur.Key()
	for _, j := range m.jobs {
		if j.key != key {
			continue
		}
		if j.running() {
			running = true
		}
		if j.phase == engine.Done {
			done = true
		}
	}
	return running, done
}

// startDownload submits the form's download.
func (m *model) startDownload() tea.Cmd {
	p := m.p
	if err := os.MkdirAll(p.dir, 0o755); err != nil {
		m.flash = "Couldn't use the folder " + p.dir + "."
		return nil
	}
	what, into := spec(p.cur)
	j := &job{phase: engine.Queued, frac: -1, names: p.outNames, detail: "Waiting for a free slot…",
		key: p.cur.Key(), title: p.info.Title, img: m.pic.img, what: what, into: into}
	h, err := m.be.Submit(m.prov, p.cur, func(st engine.Status) { m.send(jobMsg{j, st}) })
	if err != nil {
		m.flash = err.Error()
		return nil
	}
	j.h, j.id = h, h.ID()
	m.jobs = append([]*job{j}, m.jobs...)
	m.sel = j
	m.flash = ""
	m.save()
	return m.tick()
}

// cancelJob stops a running download, or removes a finished one from the list.
func (m *model) cancelJob(j *job) {
	if j.running() {
		go j.h.Cancel() // may wait for cleanup; never in the model's goroutine
		return
	}
	for i, x := range m.jobs {
		if x == j {
			m.jobs = append(m.jobs[:i], m.jobs[i+1:]...)
			break
		}
	}
	if len(m.jobs) == 0 && m.focus == secJobs {
		m.focus = m.back
	}
}

// running counts the downloads that go on or wait.
func (m *model) running() int {
	n := 0
	for _, j := range m.jobs {
		if j.running() {
			n++
		}
	}
	return n
}

// quit asks before leaving while downloads run.
func (m *model) quit() tea.Cmd {
	if m.running() > 0 && !m.confirm {
		m.confirm = true
		return nil
	}
	return m.exit()
}

func (m *model) exit() tea.Cmd {
	if m.cancelPrb != nil {
		m.cancelPrb()
	}
	if m.set.cancel != nil {
		m.set.cancel()
	}
	return tea.Quit
}

// tilde writes a folder with the home folder as ~.
func tilde(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if p == home {
			return "~"
		}
		if rest, ok := strings.CutPrefix(p, home+string(filepath.Separator)); ok {
			return "~" + string(filepath.Separator) + rest
		}
	}
	return p
}

// expandTilde is the reverse of tilde.
func expandTilde(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}
