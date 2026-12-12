// Package pick is what choosing a download needs, without a window: what a
// loaded video offers, what is chosen, which choices need ffmpeg, and the
// Request that results. The desktop app and the terminal app both show a
// Picker; they differ only in how.
package pick

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ast3rrr/vidego/internal/media"
)

var modes = media.Modes()

// Prefs are the choices remembered between runs.
type Prefs struct {
	Set        bool   `json:"set"`
	Dir        string `json:"dir"`
	Mode       int    `json:"mode"`
	VContainer string `json:"videoContainer"`
	AContainer string `json:"audioContainer"`
	VCodec     string `json:"videoCodec"`
	ACodec     string `json:"audioCodec"`
	Meta       bool   `json:"meta,omitempty"` // write tags, chapters and cover art into the files
}

// ChipOpt is one choice of a row, with everything the view shows of it
// computed: its text, whether it is unavailable and why.
type ChipOpt struct {
	Label string
	Tip   string // why it is disabled (with how to fix it), or ""
	Off   bool
}

// FmtOpt is a choice of one format.
type FmtOpt struct {
	ChipOpt
	F media.Format
}

// VGroup is the video formats of one resolution.
type VGroup struct {
	ChipOpt
	Fmts []FmtOpt
}

// Opt is one option of a row.
type Opt[T comparable] struct {
	Val T
	ChipOpt
}

func newOpts[T comparable](vals []T, label func(T) string) []Opt[T] {
	o := make([]Opt[T], len(vals))
	for i, v := range vals {
		o[i] = Opt[T]{Val: v, ChipOpt: ChipOpt{Label: label(v)}}
	}
	return o
}

// Form is what the user chose: the Request without the name and folder.
type Form struct {
	Mode         media.Mode
	Video, Audio string // format IDs
	VCont, ACont media.Container
	VCodec       media.Codec
	ACodec       media.Codec
}

// Picker is a loaded video and the choices made on it. A view reads its
// fields; the choices change only through its methods, which keep the
// derived fields in step.
type Picker struct {
	Info      *media.Info
	FFmpeg    bool   // ffmpeg is there: all options are available
	FFInstall string // what to do about a missing ffmpeg, for the reasons

	// Changed, when set, runs after every Revalidate.
	Changed func()

	F        Form
	Name     string
	Dir      string
	Groups   []VGroup
	AOpts    []FmtOpt
	GSel     int  // the group of the chosen video format; -1 for none
	CSel     int  // its index in the group
	ASel     int  // the chosen audio format; -1 for none
	OwnAud   bool // Muxed with a video that has sound of its own: no audio choice
	ModeOpts []ChipOpt

	VContOpts, AContOpts   []Opt[media.Container]
	VCodecOpts, ACodecOpts []Opt[media.Codec]

	BestVideo, BestAudio string // for the summary

	// Metadata: the Write metadata switch (remembered), what the fields edit,
	// and what the current containers can keep of it. Chapters are kept as
	// text, the way they are typed.
	MetaOn      bool
	Tags        media.Meta // the text fields and Cover; chapters are in Chapters
	Chapters    []*ChRow
	TagFields   []media.Field // the fields at least one output keeps
	TagCover    bool          // an output keeps a cover
	TagChapters bool          // an output keeps chapters
	TagNote     string        // what the containers drop
	TagReq      *media.Meta   // what the Request carries; nil when off
	TagErr      string        // what is wrong with the chapters' starts

	// Derived from the Form by revalidate.
	Cur      media.Request
	PlanErr  string
	Ext      string // ".mp4" / ".mp4 + .m4a": what the file name gets
	OutNames string // "a.mp4 + a.m4a"
	SizeText string // "≈45.1 MB"
	Reencode bool
	NeedFF   bool   // the Request needs ffmpeg and there is none
	FFWhy    string // why, with how to install it
}

// New shows a probed video with the defaults, then the saved choices. ffInstall
// is what the reasons add when ffmpeg is missing.
func New(info *media.Info, ffmpeg bool, ffInstall, dir string, pr Prefs) *Picker {
	p := &Picker{Info: info, FFmpeg: ffmpeg, FFInstall: ffInstall, Dir: dir, GSel: -1, ASel: -1, MetaOn: pr.Meta}
	p.loadTags()
	p.VContOpts = newOpts(media.VideoContainers(), media.Container.Label)
	p.AContOpts = newOpts(media.AudioContainers(), media.Container.Label)
	p.VCodecOpts = newOpts(media.VideoTargets(), media.Codec.Label)
	p.ACodecOpts = newOpts(media.AudioTargets(), media.Codec.Label)
	p.ModeOpts = make([]ChipOpt, len(modes))
	for i, m := range modes {
		p.ModeOpts[i].Label = m.Label()
	}
	p.buildChoices()
	d := media.Defaults(info)
	p.Name = d.Name
	p.F = Form{Mode: d.Mode, Video: d.Video, Audio: d.Audio,
		VCont: d.VideoContainer, ACont: d.AudioContainer, VCodec: d.VideoCodec, ACodec: d.AudioCodec}
	if pr.Mode >= 0 && pr.Mode < len(modes) && pr.Set {
		p.F.Mode = modes[pr.Mode]
	}
	if pr.VContainer != "" {
		p.F.VCont = media.Container(pr.VContainer)
	}
	if pr.AContainer != "" {
		p.F.ACont = media.Container(pr.AContainer)
	}
	if pr.VCodec != "" {
		p.F.VCodec = media.Codec(pr.VCodec)
	}
	if pr.ACodec != "" {
		p.F.ACodec = media.Codec(pr.ACodec)
	}
	if !p.FFmpeg {
		p.F, _ = p.settleAny(p.F)
	}
	p.Revalidate()
	return p
}

// SetFFmpeg tells the picker ffmpeg came or went.
func (p *Picker) SetFFmpeg(have bool) {
	if p.Info == nil {
		p.FFmpeg = have
		return
	}
	if p.FFmpeg == have {
		return
	}
	p.FFmpeg = have
	if !have {
		p.F, _ = p.settleAny(p.F)
	}
	p.Revalidate()
}

// Prefs is what to remember of the choices.
func (p *Picker) Prefs() Prefs {
	f := p.F
	return Prefs{Set: true, Dir: p.Dir, Mode: int(f.Mode),
		VContainer: string(f.VCont), AContainer: string(f.ACont),
		VCodec: string(f.VCodec), ACodec: string(f.ACodec), Meta: p.MetaOn}
}

// QualityLabel is a video format's resolution as chips and tiles show it:
// "2160p60", "1080p", "720p HDR".
func QualityLabel(f media.Format) string {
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

// SizeSuffix is " · 45.1 MB" (with "≈" when approximate), or "" when unknown.
func SizeSuffix(f media.Format) string {
	if f.Size <= 0 {
		return ""
	}
	s := media.HumanSize(f.Size)
	if f.Approx {
		s = "≈" + s
	}
	return " · " + s
}

// buildChoices makes the chip models of a loaded Video: resolutions with
// their codecs, and audio formats. Done once per video.
func (p *Picker) buildChoices() {
	p.Groups, p.AOpts = nil, nil
	idx := map[string]int{}
	for _, f := range media.VideoChoices(p.Info) {
		q := QualityLabel(f)
		gi, ok := idx[q]
		if !ok {
			gi = len(p.Groups)
			idx[q] = gi
			p.Groups = append(p.Groups, VGroup{ChipOpt: ChipOpt{Label: q}})
		}
		l := f.VCodec.Label()
		if f.HasAudio() {
			l += " + audio"
		}
		p.Groups[gi].Fmts = append(p.Groups[gi].Fmts, FmtOpt{ChipOpt: ChipOpt{Label: l + SizeSuffix(f)}, F: f})
	}
	for _, f := range media.AudioChoices(p.Info) {
		l := f.ACodec.Label()
		if f.Bitrate > 0 {
			l = fmt.Sprintf("%dk %s", int(f.Bitrate+0.5), l)
		}
		if f.Language != "" {
			l += " · " + f.Language
		}
		p.AOpts = append(p.AOpts, FmtOpt{ChipOpt: ChipOpt{Label: l + SizeSuffix(f)}, F: f})
	}
	p.BestVideo, p.BestAudio = "—", "—"
	if len(p.Groups) > 0 {
		p.BestVideo = p.Groups[0].Label
	}
	if len(p.AOpts) > 0 && p.AOpts[0].F.Bitrate > 0 {
		p.BestAudio = fmt.Sprintf("%d kbps", int(p.AOpts[0].F.Bitrate+0.5))
	}
}

// Request turns a Form into a Request; name and dir are given so that
// probing options doesn't depend on what is typed in the name field.
func (p *Picker) Request(f Form, name, dir string) media.Request {
	m := f.Mode
	r := media.Request{Info: p.Info, Mode: m, Dir: dir, Name: name}
	if m.WantsVideo() {
		r.Video, r.VideoCodec = f.Video, f.VCodec
		r.VideoContainer = f.VCont
	}
	if m.WantsAudio() {
		r.Audio, r.AudioCodec = f.Audio, f.ACodec
		if vf, ok := p.Info.Format(f.Video); ok && m == media.Muxed && vf.HasAudio() {
			r.Audio = "" // the video's own sound
		}
	}
	if m == media.Separate || m == media.AudioOnly {
		r.AudioContainer = f.ACont
	}
	r.Meta = p.TagReq
	return r
}

// ffNeed asks whether the Form needs ffmpeg, and why. A Form NewPlan
// rejects, as WebM with H.264, is not something ffmpeg could do without a
// conversion, so it counts as unavailable too; fix says whether installing
// ffmpeg would help.
func (p *Picker) ffNeed(f Form) (need bool, why string, fix bool) {
	if vf, ok := p.Info.Format(f.Video); ok && f.Mode == media.Muxed && !vf.HasAudio() {
		// Whatever the container, two streams become one file by ffmpeg.
		// Asked first, as such a pair may also fail NewPlan's check of what
		// the container holds, which says nothing about ffmpeg.
		return true, "Combining video and audio into one file needs ffmpeg.", true
	}
	plan, err := media.NewPlan(p.Request(f, "x", "/"))
	if err != nil {
		return true, err.Error(), false
	}
	need, why = plan.NeedsFFmpeg(p.Info)
	return need, why, need
}

// off decides a chip or option for a Form: unavailable when it needs ffmpeg
// and there is none, with the reason and how to get ffmpeg as its tooltip.
func (p *Picker) off(f Form) (bool, string) {
	if p.FFmpeg {
		return false, ""
	}
	need, why, fix := p.ffNeed(f)
	switch {
	case !need:
		return false, ""
	case fix:
		return true, why + " " + p.FFInstall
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
func (p *Picker) withVideo(f Form, id string) Form {
	f.Video = id
	if !p.FFmpeg {
		if vf, ok := p.Info.Format(id); ok {
			if c := asServed(vf, media.VideoContainers()); c != "" {
				f.VCont = c
			}
		}
	}
	return f
}

// withAudio selects an audio format, likewise.
func (p *Picker) withAudio(f Form, id string) Form {
	f.Audio = id
	if !p.FFmpeg {
		if af, ok := p.Info.Format(id); ok {
			if c := asServed(af, media.AudioContainers()); c != "" {
				f.ACont = c
			}
		}
	}
	return f
}

// settle makes f, in its mode, a Request that needs no ffmpeg when one
// exists: streams as the source serves them, nothing re-encoded. It keeps
// the user's choices where they already work. ok is false when the mode
// cannot be had without ffmpeg.
func (p *Picker) settle(f Form) (Form, bool) {
	if p.FFmpeg {
		return f, true
	}
	f.VCodec, f.ACodec = media.Copy, media.Copy
	m := f.Mode
	if m.WantsVideo() {
		// The sound must come with the video in one file, and not at all
		// when the file is to be silent.
		// The current one stays where it works; else the best, taking an
		// H.264 or H.265 one of the best resolution if there is, which
		// every player plays.
		best, first := "", ""
		for gi := 0; gi < len(p.Groups) && best == ""; gi++ {
			for _, o := range p.Groups[gi].Fmts {
				if (m == media.Muxed) != o.F.HasAudio() {
					continue
				}
				if o.F.ID == f.Video {
					best = o.F.ID
					break
				}
			}
		}
		if best == "" {
			for gi := 0; gi < len(p.Groups) && first == ""; gi++ {
				for _, o := range p.Groups[gi].Fmts {
					if (m == media.Muxed) != o.F.HasAudio() {
						continue
					}
					if first == "" || o.F.VCodec == media.H264 || o.F.VCodec == media.H265 {
						first = o.F.ID
						if o.F.VCodec == media.H264 || o.F.VCodec == media.H265 {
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
		f = p.withVideo(f, best)
	}
	if m.WantsAudio() && !(m == media.Muxed && p.hasOwnAudio(f.Video)) {
		if _, ok := p.Info.Format(f.Audio); !ok && len(p.AOpts) > 0 {
			f.Audio = p.AOpts[0].F.ID
		}
		f = p.withAudio(f, f.Audio)
	}
	need, _, _ := p.ffNeed(f)
	return f, !need
}

func (p *Picker) hasOwnAudio(id string) bool {
	f, ok := p.Info.Format(id)
	return ok && f.HasAudio()
}

// settleAny settles f in its own mode, or else in the first mode that can be
// had without ffmpeg.
func (p *Picker) settleAny(f Form) (Form, bool) {
	if g, ok := p.settle(f); ok {
		return g, true
	}
	for _, m := range modes {
		f2 := f
		f2.Mode = m
		if g, ok := p.settle(f2); ok {
			return g, true
		}
	}
	return f, false
}

// revalidate reads the Form into a Request, checks it with media.NewPlan and
// caches the verdict, the file names and which options are available. It
// runs when an input changes.
// Revalidate reads the form into a Request, checks it and caches the verdict.
func (p *Picker) Revalidate() {
	f := &p.F
	p.refreshTags()
	p.buildTags()
	r := p.Request(*f, p.Name, p.Dir)
	p.Cur = r
	p.Reencode = (f.Mode.WantsVideo() && r.VideoCodec != media.Copy) || (f.Mode.WantsAudio() && r.AudioCodec != media.Copy)
	p.OwnAud = f.Mode == media.Muxed && p.hasOwnAudio(f.Video)

	p.PlanErr, p.Ext, p.OutNames, p.SizeText = "", "", "", ""
	p.NeedFF, p.FFWhy = false, ""
	plan, err := media.NewPlan(r)
	if err != nil {
		p.PlanErr = err.Error()
	} else {
		names := make([]string, len(plan.Outputs))
		exts := make([]string, len(plan.Outputs))
		for i, o := range plan.Outputs {
			names[i] = filepath.Base(o.Path)
			exts[i] = "." + o.Container.Ext()
		}
		p.OutNames = strings.Join(names, " + ")
		p.Ext = strings.Join(exts, " + ")
		p.SizeText = p.estimate(plan)
		if !p.FFmpeg {
			if need, why := plan.NeedsFFmpeg(p.Info); need {
				p.NeedFF, p.FFWhy = true, why+" "+p.FFInstall
			}
		}
	}
	if p.PlanErr == "" && p.TagErr != "" {
		p.PlanErr = p.TagErr
	}
	p.refreshOptions()
	if p.Changed != nil {
		p.Changed()
	}
}

// estimate is the size of what the plan downloads: "≈45.1 MB". Output of a
// re-encode differs, so it is only an estimate; "" when no size is known.
func (p *Picker) estimate(plan media.Plan) string {
	var sum int64
	for _, id := range plan.Fetch {
		if f, ok := p.Info.Format(id); ok {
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
func (p *Picker) refreshOptions() {
	f := p.F
	p.GSel, p.CSel, p.ASel = -1, -1, -1
	for gi := range p.Groups {
		g := &p.Groups[gi]
		g.Off, g.Tip = true, ""
		for ci := range g.Fmts {
			o := &g.Fmts[ci]
			if o.F.ID == f.Video {
				p.GSel, p.CSel = gi, ci
			}
			o.Off, o.Tip = p.off(p.withVideo(f, o.F.ID))
			if !o.Off {
				g.Off = false
			} else if g.Tip == "" {
				g.Tip = o.Tip
			}
		}
		if !g.Off {
			g.Tip = ""
		}
	}
	for i := range p.AOpts {
		o := &p.AOpts[i]
		if o.F.ID == f.Audio {
			p.ASel = i
		}
		o.Off, o.Tip = p.off(p.withAudio(f, o.F.ID))
	}
	for i, m := range modes {
		o := &p.ModeOpts[i]
		g := f
		g.Mode = m
		o.Off, o.Tip = false, ""
		if !p.FFmpeg {
			if _, ok := p.settle(g); !ok {
				// The mode as it would be with the current choices says why.
				_, o.Tip = p.off(g)
				o.Off = true
			}
		}
	}
	for i := range p.VContOpts {
		g := f
		g.VCont = p.VContOpts[i].Val
		p.VContOpts[i].Off, p.VContOpts[i].Tip = p.off(g)
	}
	for i := range p.AContOpts {
		g := f
		g.ACont = p.AContOpts[i].Val
		p.AContOpts[i].Off, p.AContOpts[i].Tip = p.off(g)
	}
	for i := range p.VCodecOpts {
		g := f
		g.VCodec = p.VCodecOpts[i].Val
		p.VCodecOpts[i].Off, p.VCodecOpts[i].Tip = p.off(g)
	}
	for i := range p.ACodecOpts {
		g := f
		g.ACodec = p.ACodecOpts[i].Val
		p.ACodecOpts[i].Off, p.ACodecOpts[i].Tip = p.off(g)
	}
}

// SetMode switches the stream mode. Without ffmpeg the choices follow to
// ones that work in the new mode.
func (p *Picker) SetMode(i int) {
	f := p.F
	f.Mode = modes[i]
	f, _ = p.settle(f)
	p.F = f
	p.Revalidate()
}

// SetGroup chooses a resolution: the format of the codec already chosen if
// it has one there, else the first available one, as listed best first.
func (p *Picker) SetGroup(gi int) {
	g := p.Groups[gi]
	pick := -1
	if cur, ok := p.Info.Format(p.F.Video); ok {
		for ci, o := range g.Fmts {
			if !o.Off && o.F.VCodec == cur.VCodec && o.F.HasAudio() == cur.HasAudio() {
				pick = ci
				break
			}
		}
	}
	for ci, o := range g.Fmts {
		if pick < 0 && !o.Off {
			pick = ci
		}
	}
	if pick < 0 {
		return
	}
	p.SetVideo(g.Fmts[pick].F.ID)
}

func (p *Picker) SetVideo(id string) {
	p.F = p.withVideo(p.F, id)
	p.Revalidate()
}

func (p *Picker) SetAudio(id string) {
	p.F = p.withAudio(p.F, id)
	p.Revalidate()
}

// ChRow is one chapter as the form edits it: its start as the user typed
// it, and the texts the view shows of it, computed when rows come or go.
type ChRow struct {
	Start, Title string
	StartLabel   string // "Chapter 2 start"
	TitleLabel   string
	RemoveLabel  string
	Placeholder  string // "Chapter 2": what an empty title becomes
}

// loadTags prefills the tags from what the video says. The user's edits
// stay until the next load.
func (p *Picker) loadTags() {
	p.Tags = media.DefaultMeta(p.Info)
	p.setChapterRows(p.Tags.Chapters)
	p.Tags.Chapters = nil
}

// setChapterRows replaces the chapter rows.
func (p *Picker) setChapterRows(cs []media.Chapter) {
	p.Chapters = make([]*ChRow, len(cs))
	for i, c := range cs {
		p.Chapters[i] = &ChRow{Start: media.FormatClock(c.Start), Title: c.Title}
	}
	p.labelChapters()
}

// labelChapters gives every row the texts that carry its number.
func (p *Picker) labelChapters() {
	for i, r := range p.Chapters {
		n := strconv.Itoa(i + 1)
		r.StartLabel = "Chapter " + n + " start"
		r.TitleLabel = "Chapter " + n + " title"
		r.RemoveLabel = "Remove chapter " + n
		r.Placeholder = "Chapter " + n
	}
}

// AddChapter adds a chapter after the last: half a minute on, or half way
// to the end of a short video.
func (p *Picker) AddChapter() {
	var start time.Duration
	if n := len(p.Chapters); n > 0 {
		last, err := media.ParseClock(p.Chapters[n-1].Start)
		if err != nil {
			last = 0
		}
		start = last + 30*time.Second
		if d := p.Info.Duration; d > 0 && start >= d {
			start = (last + (d-last)/2).Round(time.Second)
			if start <= last {
				start = last + time.Second
			}
		}
	}
	p.Chapters = append(p.Chapters, &ChRow{Start: media.FormatClock(start)})
	p.labelChapters()
	p.Revalidate()
}

// RemoveChapter drops one chapter row.
func (p *Picker) RemoveChapter(r *ChRow) {
	if i := slices.Index(p.Chapters, r); i >= 0 {
		p.Chapters = slices.Delete(p.Chapters, i, i+1)
		p.labelChapters()
		p.Revalidate()
	}
}

// ResetChapters brings back the video's own chapters.
func (p *Picker) ResetChapters() {
	p.setChapterRows(p.Info.Chapters)
	p.Revalidate()
}

// refreshTags works out what the current choice of containers can hold, for
// the section to offer: the fields, chapters and cover of at least one
// output, and a line on what the containers drop.
func (p *Picker) refreshTags() {
	var cs []media.Container
	if p.F.Mode.WantsVideo() {
		cs = append(cs, p.F.VCont)
	}
	if p.F.Mode == media.Separate || p.F.Mode == media.AudioOnly {
		cs = append(cs, p.F.ACont)
	}
	p.TagFields, p.TagCover, p.TagChapters = p.TagFields[:0], false, false
	var notes []string
	for _, c := range cs {
		s := c.MetaSupport()
		p.TagCover = p.TagCover || s.Cover
		p.TagChapters = p.TagChapters || s.Chapters
		if d := c.Drops(); d != "" && !slices.Contains(notes, d) {
			notes = append(notes, d)
		}
	}
	for _, f := range media.Fields() {
		for _, c := range cs {
			if c.MetaSupport().Has(f) {
				p.TagFields = append(p.TagFields, f)
				break
			}
		}
	}
	p.TagNote = strings.Join(notes, " ")
}

// buildTags reads the Form into the Request's Meta: nil unless writing
// metadata is on (and possible), and says what is wrong with a chapter's
// start in tagErr.
func (p *Picker) buildTags() {
	p.TagReq, p.TagErr = nil, ""
	if !p.MetaOn || !p.FFmpeg {
		return
	}
	m := p.Tags
	m.Chapters = nil
	for i, r := range p.Chapters {
		d, err := media.ParseClock(r.Start)
		if err != nil {
			if p.TagChapters && p.TagErr == "" {
				p.TagErr = fmt.Sprintf("Chapter %d: %s", i+1, err.Error())
			}
			continue
		}
		m.Chapters = append(m.Chapters, media.Chapter{Start: d, Title: r.Title})
	}
	p.TagReq = &m
}

// TagsTip is why writing tags is unavailable, when ffmpeg is missing.
func (p *Picker) TagsTip() string { return "Writing tags needs ffmpeg. " + p.FFInstall }

// LabelOf is the label of the option with value v, or "".
func LabelOf[T comparable](opts []Opt[T], v T) string {
	for i := range opts {
		if opts[i].Val == v {
			return opts[i].Label
		}
	}
	return ""
}
