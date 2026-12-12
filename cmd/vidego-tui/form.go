package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ast3rrr/vidego/internal/media"
)

// This file is the desktop app's form logic (state.go at the repository
// root) without the window: what a loaded video offers, what is chosen, and
// which choices need ffmpeg. The root package cannot be imported, so it is a
// copy; the model's tests cover it.

var (
	modes = media.Modes()
)

// chipOpt is one choice of a row, with everything the view shows of it
// computed: its text, whether it is unavailable and why.
type chipOpt struct {
	label string
	tip   string // why it is disabled (with how to fix it), or ""
	off   bool
}

// fmtOpt is a choice of one format.
type fmtOpt struct {
	chipOpt
	f media.Format
}

// vgroup is the video formats of one resolution.
type vgroup struct {
	chipOpt
	fmts []fmtOpt
}

// opt is one option of a row.
type opt[T comparable] struct {
	val T
	chipOpt
}

func newOpts[T comparable](vals []T, label func(T) string) []opt[T] {
	o := make([]opt[T], len(vals))
	for i, v := range vals {
		o[i] = opt[T]{val: v, chipOpt: chipOpt{label: label(v)}}
	}
	return o
}

// form is what the user chose: the request without the name and folder.
type form struct {
	mode         media.Mode
	video, audio string // format IDs
	vcont, acont media.Container
	vcodec       media.Codec
	acodec       media.Codec
}

// picker is a loaded video and the choices made on it. Its fields are read
// by the view and changed only through its methods.
type picker struct {
	info      *media.Info
	ffmpeg    bool   // ffmpeg is there: all options are available
	ffInstall string // what to do about a missing ffmpeg, for the reasons

	f       form
	name    string
	dir     string
	groups  []vgroup
	aopts   []fmtOpt
	gsel    int  // the group of the chosen video format; -1 for none
	csel    int  // its index in the group
	asel    int  // the chosen audio format; -1 for none
	ownAud  bool // Muxed with a video that has sound of its own: no audio choice
	modeOpt []chipOpt

	vcontOpts, acontOpts   []opt[media.Container]
	vcodecOpts, acodecOpts []opt[media.Codec]

	bestVideo, bestAudio string // for the summary

	// Metadata: the Write metadata switch (remembered), what the fields edit,
	// and what the current containers can keep of it. Chapters are kept as
	// text, the way they are typed.
	metaOn      bool
	tags        media.Meta // the text fields and Cover; chapters are in chRows
	chRows      []*chRow
	tagFields   []media.Field // the fields at least one output keeps
	tagCover    bool          // an output keeps a cover
	tagChapters bool          // an output keeps chapters
	tagNote     string        // what the containers drop
	tagReq      *media.Meta   // what the request carries; nil when off
	tagErr      string        // what is wrong with the chapters' starts

	// Derived from the form by revalidate.
	cur      media.Request
	planErr  string
	ext      string // ".mp4" / ".mp4 + .m4a": what the file name gets
	outNames string // "a.mp4 + a.m4a"
	sizeText string // "≈45.1 MB"
	reencode bool
	needFF   bool   // the request needs ffmpeg and there is none
	ffWhy    string // why, with how to install it
}

// newPicker shows a probed video with the defaults, then the saved choices.
func newPicker(info *media.Info, ffmpeg bool, ffInstall, dir string, pr prefs) *picker {
	a := &picker{info: info, ffmpeg: ffmpeg, ffInstall: ffInstall, dir: dir, gsel: -1, asel: -1, metaOn: pr.Meta}
	a.loadTags()
	a.vcontOpts = newOpts(media.VideoContainers(), media.Container.Label)
	a.acontOpts = newOpts(media.AudioContainers(), media.Container.Label)
	a.vcodecOpts = newOpts(media.VideoTargets(), media.Codec.Label)
	a.acodecOpts = newOpts(media.AudioTargets(), media.Codec.Label)
	a.modeOpt = make([]chipOpt, len(modes))
	for i, m := range modes {
		a.modeOpt[i].label = m.Label()
	}
	a.buildChoices()
	d := media.Defaults(info)
	a.name = d.Name
	a.f = form{mode: d.Mode, video: d.Video, audio: d.Audio,
		vcont: d.VideoContainer, acont: d.AudioContainer, vcodec: d.VideoCodec, acodec: d.AudioCodec}
	if pr.Mode >= 0 && pr.Mode < len(modes) && pr.Set {
		a.f.mode = modes[pr.Mode]
	}
	if pr.VContainer != "" {
		a.f.vcont = media.Container(pr.VContainer)
	}
	if pr.AContainer != "" {
		a.f.acont = media.Container(pr.AContainer)
	}
	if pr.VCodec != "" {
		a.f.vcodec = media.Codec(pr.VCodec)
	}
	if pr.ACodec != "" {
		a.f.acodec = media.Codec(pr.ACodec)
	}
	if !a.ffmpeg {
		a.f, _ = a.settleAny(a.f)
	}
	a.revalidate()
	return a
}

// setFFmpeg tells the picker ffmpeg came or went.
func (a *picker) setFFmpeg(have bool) {
	if a.ffmpeg == have {
		return
	}
	a.ffmpeg = have
	if !have {
		a.f, _ = a.settleAny(a.f)
	}
	a.revalidate()
}

// prefs is what to remember of the choices.
func (a *picker) prefs() prefs {
	f := a.f
	return prefs{Set: true, Dir: a.dir, Mode: int(f.mode),
		VContainer: string(f.vcont), AContainer: string(f.acont),
		VCodec: string(f.vcodec), ACodec: string(f.acodec), Meta: a.metaOn}
}

// qualityLabel is a video format's resolution as chips and tiles show it:
// "2160p60", "1080p", "720p HDR".
func qualityLabel(f media.Format) string {
	q := fmt.Sprintf("%dp", f.Height)
	if f.Height == 0 {
		q = fmt.Sprintf("%d×?", f.Width)
	}
	if fps := int(f.FPS + 0.5); fps > 30 {
		q += fmt.Sprint(fps)
	}
	if f.HDR {
		q += " HDR"
	}
	return q
}

func sizeSuffix(f media.Format) string {
	if f.Size <= 0 {
		return ""
	}
	s := media.HumanSize(f.Size)
	if f.Approx {
		s = "≈" + s
	}
	return " · " + s
}

// buildChoices makes the chip models of a loaded video: resolutions with
// their codecs, and audio formats. Done once per video.
func (a *picker) buildChoices() {
	a.groups, a.aopts = nil, nil
	idx := map[string]int{}
	for _, f := range media.VideoChoices(a.info) {
		q := qualityLabel(f)
		gi, ok := idx[q]
		if !ok {
			gi = len(a.groups)
			idx[q] = gi
			a.groups = append(a.groups, vgroup{chipOpt: chipOpt{label: q}})
		}
		l := f.VCodec.Label()
		if f.HasAudio() {
			l += " + audio"
		}
		a.groups[gi].fmts = append(a.groups[gi].fmts, fmtOpt{chipOpt: chipOpt{label: l + sizeSuffix(f)}, f: f})
	}
	for _, f := range media.AudioChoices(a.info) {
		l := f.ACodec.Label()
		if f.Bitrate > 0 {
			l = fmt.Sprintf("%dk %s", int(f.Bitrate+0.5), l)
		}
		if f.Language != "" {
			l += " · " + f.Language
		}
		a.aopts = append(a.aopts, fmtOpt{chipOpt: chipOpt{label: l + sizeSuffix(f)}, f: f})
	}
	a.bestVideo, a.bestAudio = "—", "—"
	if len(a.groups) > 0 {
		a.bestVideo = a.groups[0].label
	}
	if len(a.aopts) > 0 && a.aopts[0].f.Bitrate > 0 {
		a.bestAudio = fmt.Sprintf("%d kbps", int(a.aopts[0].f.Bitrate+0.5))
	}
}

// request turns a form into a request; name and dir are given so that
// probing options doesn't depend on what is typed in the name field.
func (a *picker) request(f form, name, dir string) media.Request {
	m := f.mode
	r := media.Request{Info: a.info, Mode: m, Dir: dir, Name: name}
	if m.WantsVideo() {
		r.Video, r.VideoCodec = f.video, f.vcodec
		r.VideoContainer = f.vcont
	}
	if m.WantsAudio() {
		r.Audio, r.AudioCodec = f.audio, f.acodec
		if vf, ok := a.info.Format(f.video); ok && m == media.Muxed && vf.HasAudio() {
			r.Audio = "" // the video's own sound
		}
	}
	if m == media.Separate || m == media.AudioOnly {
		r.AudioContainer = f.acont
	}
	r.Meta = a.tagReq
	return r
}

// ffNeed asks whether the form needs ffmpeg, and why. A form NewPlan
// rejects, as WebM with H.264, is not something ffmpeg could do without a
// conversion, so it counts as unavailable too; fix says whether installing
// ffmpeg would help.
func (a *picker) ffNeed(f form) (need bool, why string, fix bool) {
	if vf, ok := a.info.Format(f.video); ok && f.mode == media.Muxed && !vf.HasAudio() {
		// Whatever the container, two streams become one file by ffmpeg.
		// Asked first, as such a pair may also fail NewPlan's check of what
		// the container holds, which says nothing about ffmpeg.
		return true, "Combining video and audio into one file needs ffmpeg.", true
	}
	plan, err := media.NewPlan(a.request(f, "x", "/"))
	if err != nil {
		return true, err.Error(), false
	}
	need, why = plan.NeedsFFmpeg(a.info)
	return need, why, need
}

// off decides a chip or option for a form: unavailable when it needs ffmpeg
// and there is none, with the reason and how to get ffmpeg as its tooltip.
func (a *picker) off(f form) (bool, string) {
	if a.ffmpeg {
		return false, ""
	}
	need, why, fix := a.ffNeed(f)
	switch {
	case !need:
		return false, ""
	case fix:
		return true, why + " " + a.ffInstall
	}
	return true, why
}

// asServed is the container a stream comes in, when it is one the app offers.
func asServed(f media.Format, cs []media.Container) media.Container {
	for _, c := range cs {
		if strings.EqualFold(f.Ext, c.Ext()) {
			return c
		}
	}
	return ""
}

// withVideo selects a video format. Without ffmpeg the file keeps the
// container the stream comes in, which needs none.
func (a *picker) withVideo(f form, id string) form {
	f.video = id
	if !a.ffmpeg {
		if vf, ok := a.info.Format(id); ok {
			if c := asServed(vf, media.VideoContainers()); c != "" {
				f.vcont = c
			}
		}
	}
	return f
}

// withAudio selects an audio format, likewise.
func (a *picker) withAudio(f form, id string) form {
	f.audio = id
	if !a.ffmpeg {
		if af, ok := a.info.Format(id); ok {
			if c := asServed(af, media.AudioContainers()); c != "" {
				f.acont = c
			}
		}
	}
	return f
}

// settle makes f, in its mode, a request that needs no ffmpeg when one
// exists: streams as the source serves them, nothing re-encoded. It keeps
// the user's choices where they already work. ok is false when the mode
// cannot be had without ffmpeg.
func (a *picker) settle(f form) (form, bool) {
	if a.ffmpeg {
		return f, true
	}
	f.vcodec, f.acodec = media.Copy, media.Copy
	m := f.mode
	if m.WantsVideo() {
		// The sound must come with the video in one file, and not at all
		// when the file is to be silent.
		// The current one stays where it works; else the best, taking an
		// H.264 or H.265 one of the best resolution if there is, which
		// every player plays.
		best, first := "", ""
		for gi := 0; gi < len(a.groups) && best == ""; gi++ {
			for _, o := range a.groups[gi].fmts {
				if (m == media.Muxed) != o.f.HasAudio() {
					continue
				}
				if o.f.ID == f.video {
					best = o.f.ID
					break
				}
			}
		}
		if best == "" {
			for gi := 0; gi < len(a.groups) && first == ""; gi++ {
				for _, o := range a.groups[gi].fmts {
					if (m == media.Muxed) != o.f.HasAudio() {
						continue
					}
					if first == "" || o.f.VCodec == media.H264 || o.f.VCodec == media.H265 {
						first = o.f.ID
						if o.f.VCodec == media.H264 || o.f.VCodec == media.H265 {
							break
						}
					}
				}
			}
			best = first
		}
		if best == "" {
			return f, false
		}
		f = a.withVideo(f, best)
	}
	if m.WantsAudio() && !(m == media.Muxed && a.hasOwnAudio(f.video)) {
		if _, ok := a.info.Format(f.audio); !ok && len(a.aopts) > 0 {
			f.audio = a.aopts[0].f.ID
		}
		f = a.withAudio(f, f.audio)
	}
	need, _, _ := a.ffNeed(f)
	return f, !need
}

func (a *picker) hasOwnAudio(id string) bool {
	f, ok := a.info.Format(id)
	return ok && f.HasAudio()
}

// settleAny settles f in its own mode, or else in the first mode that can be
// had without ffmpeg.
func (a *picker) settleAny(f form) (form, bool) {
	if g, ok := a.settle(f); ok {
		return g, true
	}
	for _, m := range modes {
		f2 := f
		f2.mode = m
		if g, ok := a.settle(f2); ok {
			return g, true
		}
	}
	return f, false
}

// revalidate reads the form into a request, checks it with media.NewPlan and
// caches the verdict, the file names and which options are available. It
// runs when an input changes.
func (a *picker) revalidate() {
	f := &a.f
	a.refreshTags()
	a.buildTags()
	r := a.request(*f, a.name, a.dir)
	a.cur = r
	a.reencode = (f.mode.WantsVideo() && r.VideoCodec != media.Copy) || (f.mode.WantsAudio() && r.AudioCodec != media.Copy)
	a.ownAud = f.mode == media.Muxed && a.hasOwnAudio(f.video)

	a.planErr, a.ext, a.outNames, a.sizeText = "", "", "", ""
	a.needFF, a.ffWhy = false, ""
	plan, err := media.NewPlan(r)
	if err != nil {
		a.planErr = err.Error()
	} else {
		names := make([]string, len(plan.Outputs))
		exts := make([]string, len(plan.Outputs))
		for i, o := range plan.Outputs {
			names[i] = filepath.Base(o.Path)
			exts[i] = "." + o.Container.Ext()
		}
		a.outNames = strings.Join(names, " + ")
		a.ext = strings.Join(exts, " + ")
		a.sizeText = a.estimate(plan)
		if !a.ffmpeg {
			if need, why := plan.NeedsFFmpeg(a.info); need {
				a.needFF, a.ffWhy = true, why+" "+a.ffInstall
			}
		}
	}
	if a.planErr == "" && a.tagErr != "" {
		a.planErr = a.tagErr
	}
	a.refreshOptions()
}

// estimate is the size of what the plan downloads: "≈45.1 MB". Output of a
// re-encode differs, so it is only an estimate; "" when no size is known.
func (a *picker) estimate(plan media.Plan) string {
	var sum int64
	for _, id := range plan.Fetch {
		if f, ok := a.info.Format(id); ok {
			sum += f.Size
		}
	}
	if sum <= 0 {
		return "—"
	}
	return "≈" + media.HumanSize(sum)
}

// refreshOptions recomputes which chips and options are chosen and which
// are unavailable without ffmpeg. With ffmpeg all of them are available.
func (a *picker) refreshOptions() {
	f := a.f
	a.gsel, a.csel, a.asel = -1, -1, -1
	for gi := range a.groups {
		g := &a.groups[gi]
		g.off, g.tip = true, ""
		for ci := range g.fmts {
			o := &g.fmts[ci]
			if o.f.ID == f.video {
				a.gsel, a.csel = gi, ci
			}
			o.off, o.tip = a.off(a.withVideo(f, o.f.ID))
			if !o.off {
				g.off = false
			} else if g.tip == "" {
				g.tip = o.tip
			}
		}
		if !g.off {
			g.tip = ""
		}
	}
	for i := range a.aopts {
		o := &a.aopts[i]
		if o.f.ID == f.audio {
			a.asel = i
		}
		o.off, o.tip = a.off(a.withAudio(f, o.f.ID))
	}
	for i, m := range modes {
		o := &a.modeOpt[i]
		g := f
		g.mode = m
		o.off, o.tip = false, ""
		if !a.ffmpeg {
			if _, ok := a.settle(g); !ok {
				// The mode as it would be with the current choices says why.
				_, o.tip = a.off(g)
				o.off = true
			}
		}
	}
	for i := range a.vcontOpts {
		g := f
		g.vcont = a.vcontOpts[i].val
		a.vcontOpts[i].off, a.vcontOpts[i].tip = a.off(g)
	}
	for i := range a.acontOpts {
		g := f
		g.acont = a.acontOpts[i].val
		a.acontOpts[i].off, a.acontOpts[i].tip = a.off(g)
	}
	for i := range a.vcodecOpts {
		g := f
		g.vcodec = a.vcodecOpts[i].val
		a.vcodecOpts[i].off, a.vcodecOpts[i].tip = a.off(g)
	}
	for i := range a.acodecOpts {
		g := f
		g.acodec = a.acodecOpts[i].val
		a.acodecOpts[i].off, a.acodecOpts[i].tip = a.off(g)
	}
}

// setMode switches the stream mode. Without ffmpeg the choices follow to
// ones that work in the new mode.
func (a *picker) setMode(i int) {
	f := a.f
	f.mode = modes[i]
	f, _ = a.settle(f)
	a.f = f
	a.revalidate()
}

// setGroup chooses a resolution: the format of the codec already chosen if
// it has one there, else the first available one, as listed best first.
func (a *picker) setGroup(gi int) {
	g := a.groups[gi]
	pick := -1
	if cur, ok := a.info.Format(a.f.video); ok {
		for ci, o := range g.fmts {
			if !o.off && o.f.VCodec == cur.VCodec && o.f.HasAudio() == cur.HasAudio() {
				pick = ci
				break
			}
		}
	}
	for ci, o := range g.fmts {
		if pick < 0 && !o.off {
			pick = ci
		}
	}
	if pick < 0 {
		return
	}
	a.setVideo(g.fmts[pick].f.ID)
}

func (a *picker) setVideo(id string) {
	a.f = a.withVideo(a.f, id)
	a.revalidate()
}

func (a *picker) setAudio(id string) {
	a.f = a.withAudio(a.f, id)
	a.revalidate()
}

// chRow is one chapter as the form edits it: its start as the user typed it.
type chRow struct{ start, title string }

// tagsTip is why the Metadata switch is dim.
func (a *picker) tagsTip() string { return "Writing tags needs ffmpeg. " + a.ffInstall }

// loadTags prefills the tags from what the video says.
func (a *picker) loadTags() {
	a.tags = media.DefaultMeta(a.info)
	a.setChapterRows(a.tags.Chapters)
	a.tags.Chapters = nil
}

func (a *picker) setChapterRows(cs []media.Chapter) {
	a.chRows = make([]*chRow, len(cs))
	for i, c := range cs {
		a.chRows[i] = &chRow{start: media.FormatClock(c.Start), title: c.Title}
	}
}

// addChapter adds a chapter after the last: half a minute on, or half way
// to the end of a short video.
func (a *picker) addChapter() {
	var start time.Duration
	if n := len(a.chRows); n > 0 {
		last, err := media.ParseClock(a.chRows[n-1].start)
		if err != nil {
			last = 0
		}
		start = last + 30*time.Second
		if d := a.info.Duration; d > 0 && start >= d {
			start = (last + (d-last)/2).Round(time.Second)
			if start <= last {
				start = last + time.Second
			}
		}
	}
	a.chRows = append(a.chRows, &chRow{start: media.FormatClock(start)})
	a.revalidate()
}

func (a *picker) removeChapter(i int) {
	if i >= 0 && i < len(a.chRows) {
		a.chRows = slices.Delete(a.chRows, i, i+1)
		a.revalidate()
	}
}

// resetChapters brings back the video's own chapters.
func (a *picker) resetChapters() {
	a.setChapterRows(a.info.Chapters)
	a.revalidate()
}

// chapterName is what an untitled chapter is called.
func chapterName(i int) string { return "Chapter " + strconv.Itoa(i+1) }

// refreshTags works out what the current containers can hold: the fields,
// chapters and cover of at least one output, and a line on what they drop.
func (a *picker) refreshTags() {
	var cs []media.Container
	if a.f.mode.WantsVideo() {
		cs = append(cs, a.f.vcont)
	}
	if a.f.mode == media.Separate || a.f.mode == media.AudioOnly {
		cs = append(cs, a.f.acont)
	}
	a.tagFields, a.tagCover, a.tagChapters = a.tagFields[:0], false, false
	var notes []string
	for _, c := range cs {
		s := c.MetaSupport()
		a.tagCover = a.tagCover || s.Cover
		a.tagChapters = a.tagChapters || s.Chapters
		if d := c.Drops(); d != "" && !slices.Contains(notes, d) {
			notes = append(notes, d)
		}
	}
	for _, f := range media.Fields() {
		for _, c := range cs {
			if c.MetaSupport().Has(f) {
				a.tagFields = append(a.tagFields, f)
				break
			}
		}
	}
	a.tagNote = strings.Join(notes, " ")
}

// buildTags reads the form into the request's Meta: nil unless writing
// metadata is on (and possible), and says what is wrong with a chapter's
// start in tagErr.
func (a *picker) buildTags() {
	a.tagReq, a.tagErr = nil, ""
	if !a.metaOn || !a.ffmpeg {
		return
	}
	m := a.tags
	m.Chapters = nil
	for i, r := range a.chRows {
		d, err := media.ParseClock(r.start)
		if err != nil {
			if a.tagChapters && a.tagErr == "" {
				a.tagErr = fmt.Sprintf("Chapter %d: %s", i+1, err.Error())
			}
			continue
		}
		m.Chapters = append(m.Chapters, media.Chapter{Start: d, Title: r.title})
	}
	a.tagReq = &m
}
