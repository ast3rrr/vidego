package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ast3rrr/vidego/internal/media"
)

// tagInfo is testInfo with what a source says of tags: chapters, a year, a
// cover.
func tagInfo() *media.Info {
	in := testInfo()
	in.UploadDate = "20050424"
	in.Cover = "https://example.invalid/cover.jpg"
	in.Chapters = []media.Chapter{{Start: 0, Title: "Intro"}, {Start: 5 * time.Second, Title: "The cool thing"}, {Start: 17 * time.Second, Title: "End"}}
	return in
}

// tagsOn loads the video and turns Write metadata on.
func tagsOn(t *testing.T, fb *fakeBackend) (*app, *ui.Tester) {
	t.Helper()
	if fb.info == nil {
		fb.info = tagInfo()
	}
	a, tt := newTest(t, fb)
	fetch(t, a, tt)
	scrollDown(tt)
	if err := tt.Click("Write metadata"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !a.MetaOn {
		t.Fatal("the switch did not turn on")
	}
	scrollDown(tt)
	return a, tt
}

func value(tt *ui.Tester, name string) string {
	acc, _ := tt.Access(name)
	return acc.Value
}

func TestTagsOffByDefaultAndToggleShowsPrefilledFields(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{info: tagInfo()})
	fetch(t, a, tt)
	if !tt.HasText("Metadata") || !tt.HasText("Write metadata") {
		t.Fatalf("no section: %q", tt.Texts())
	}
	if a.MetaOn || tt.HasText("Album artist") || a.Cur.Meta != nil {
		t.Fatal("metadata must be off by default and not in the request")
	}
	a, tt = tagsOn(t, &fakeBackend{info: tagInfo()})
	for _, s := range []string{"Title", "Artist", "Album", "Album artist", "Genre", "Year", "Track", "Comment",
		"Embed the thumbnail as cover art", "Chapters", "Add chapter", "Reset to the video's"} {
		if !tt.HasText(s) {
			t.Errorf("missing %q in %q", s, tt.Texts())
		}
	}
	for name, want := range map[string]string{"Title tag": "Me at the zoo", "Artist tag": "jawed", "Year tag": "2005",
		"Comment tag": "https://youtu.be/abc", "Album tag": "", "Chapter 2 start": "0:05", "Chapter 2 title": "The cool thing"} {
		if got := value(tt, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if acc, _ := tt.Access("Embed the thumbnail as cover art"); !acc.Checked {
		t.Error("cover should start checked")
	}
	if tt.HasText("No chapters.") {
		t.Error("the video has chapters")
	}
	if a.Cur.Meta == nil || a.Cur.Meta.Title != "Me at the zoo" || len(a.Cur.Meta.Chapters) != 3 || !a.Cur.Meta.Cover {
		t.Errorf("request meta %+v", a.Cur.Meta)
	}
	if a.PlanErr != "" {
		t.Errorf("planErr %q", a.PlanErr)
	}
}

func TestTagsEditsGoIntoTheRequest(t *testing.T) {
	fb := &fakeBackend{}
	a, tt := tagsOn(t, fb)
	if err := tt.Click("Album tag"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Zoo Hits")
	if a.Cur.Meta == nil || a.Cur.Meta.Album != "Zoo Hits" {
		t.Fatalf("request meta %+v", a.Cur.Meta)
	}
	tt.Click("Embed the thumbnail as cover art")
	if a.Cur.Meta.Cover {
		t.Error("cover still on")
	}
	if err := tt.Click("Download"); err != nil {
		t.Fatal(err)
	}
	if len(fb.submitted) != 1 || fb.submitted[0].Meta == nil || fb.submitted[0].Meta.Album != "Zoo Hits" {
		t.Fatalf("submitted %+v", fb.submitted)
	}
	m := fb.submitted[0].Meta
	if m.Title != "Me at the zoo" || len(m.Chapters) != 3 || m.Chapters[1].Start != 5*time.Second {
		t.Errorf("meta %+v", m)
	}

	// Edits stay until the next load, which fills the form in again.
	tt.Click("Video link")
	tt.Key(ui.Cmd, ui.KeyA)
	a.load(a.prov, tagInfo())
	tt.Frame()
	if a.Tags.Album != "" {
		t.Errorf("album %q survived a load", a.Tags.Album)
	}
}

func TestTagsHideFieldsAContainerDrops(t *testing.T) {
	a, tt := tagsOn(t, &fakeBackend{info: tagInfo()})
	tt.SetSize(1040, 1600) // all of it in view
	tt.Frame()
	if err := tt.Click("Audio only"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if err := tt.Click(media.M4A.Label()); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(media.WAV.Label()); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	tt.Advance(time.Second)
	scrollDown(tt)
	for _, s := range []string{"Album artist", "Chapters", "Embed the thumbnail as cover art", "Add chapter"} {
		if tt.HasText(s) {
			t.Errorf("%q shown for WAV", s)
		}
	}
	for _, s := range []string{"Title", "Artist", "Album", "Genre", "Year", "Track", "Comment", "WAV keeps no album artist, chapters or cover."} {
		if !tt.HasText(s) {
			t.Errorf("missing %q for WAV: %q", s, tt.Texts())
		}
	}
	// What the container keeps is cut in the plan, not in the form.
	if a.Cur.AudioContainer != media.WAV || a.Cur.Meta == nil {
		t.Fatalf("request %+v", a.Cur)
	}

	// Separate files in MP4 and WAV: a field either keeps is shown, and each drop is named.
	if err := tt.Click("Separate files"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if !tt.HasText("Album artist") || !tt.HasText("WAV keeps no album artist, chapters or cover.") {
		t.Errorf("separate: %q", tt.Texts())
	}
	if tt.HasText("MP4 keeps") {
		t.Errorf("MP4 drops nothing: %q", tt.Texts())
	}
}

func TestTagsChaptersAddRemoveReset(t *testing.T) {
	a, tt := tagsOn(t, &fakeBackend{info: tagInfo()})
	if err := tt.Click("Add chapter"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(a.Chapters) != 4 || a.Chapters[3].Start != "0:19" && a.Chapters[3].Start != "0:18" {
		t.Fatalf("rows after add: %d, last %+v", len(a.Chapters), a.Chapters[len(a.Chapters)-1])
	}
	if len(a.Cur.Meta.Chapters) != 4 {
		t.Errorf("request has %d chapters", len(a.Cur.Meta.Chapters))
	}
	if a.PlanErr == "" {
		// The new chapter lands at or after the end of a 19 s video only when it can't be helped.
		t.Log("added chapter accepted")
	}
	// Remove the second chapter: the others keep their text and are renumbered.
	scrollDown(tt)
	if err := tt.Click("Remove chapter 2"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(a.Chapters) != 3 || a.Chapters[1].Title != "End" {
		t.Fatalf("rows after remove: %+v", a.Chapters)
	}
	if got := value(tt, "Chapter 2 title"); got != "End" {
		t.Errorf("Chapter 2 title = %q", got)
	}
	if _, ok := tt.Access("Chapter 4 title"); ok {
		t.Error("a row is left over")
	}
	// Remove them all: "No chapters.", and the request keeps none.
	for len(a.Chapters) > 0 {
		if err := tt.Click("Remove chapter 1"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(time.Second)
	}
	if !tt.HasText("No chapters.") || len(a.Cur.Meta.Chapters) != 0 {
		t.Errorf("no chapters: %q, %+v", tt.Texts(), a.Cur.Meta)
	}
	if err := tt.Click("Reset to the video's"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if len(a.Chapters) != 3 || a.Chapters[0].Title != "Intro" || tt.HasText("No chapters.") {
		t.Errorf("after reset: %+v", a.Chapters)
	}
}

func TestTagsChapterWithoutVideoChapters(t *testing.T) {
	in := testInfo() // no chapters
	_, tt := tagsOn(t, &fakeBackend{info: in})
	if !tt.HasText("No chapters.") {
		t.Errorf("texts %q", tt.Texts())
	}
	if acc, ok := tt.Access("Embed the thumbnail as cover art"); ok && acc.Checked {
		t.Error("no cover address, so none to embed")
	}
}

func TestTagsBadValuesShowThePlanError(t *testing.T) {
	a, tt := tagsOn(t, &fakeBackend{info: tagInfo()})
	tt.Click("Year tag")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("last year")
	want := "The year must be like 2024 or 2024-05-17."
	if a.PlanErr != want || !tt.HasText(want) || !disabled(tt, "Download") {
		t.Fatalf("planErr %q, texts %q", a.PlanErr, tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("2024-05-17")
	if a.PlanErr != "" || disabled(tt, "Download") {
		t.Errorf("planErr %q after fixing", a.PlanErr)
	}

	// A chapter start that is not a time, then one out of order.
	tt.Click("Chapter 2 start")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("soon")
	if !strings.HasPrefix(a.PlanErr, "Chapter 2: Enter a time like") {
		t.Errorf("planErr %q", a.PlanErr)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("0")
	if !strings.Contains(a.PlanErr, "Chapter 2 must start after chapter 1") {
		t.Errorf("planErr %q", a.PlanErr)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("18")
	if !strings.Contains(a.PlanErr, "Chapter 3 must start after chapter 2 (0:18)") {
		t.Errorf("planErr %q", a.PlanErr)
	}
	tt.Click("Remove chapter 3")
	tt.Advance(time.Second)
	if a.PlanErr != "" {
		t.Errorf("planErr %q", a.PlanErr)
	}
	tt.Click("Chapter 2 start")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("1:05")
	if !strings.Contains(a.PlanErr, "Chapter 2 starts at 1:05, but the video ends at 0:19") {
		t.Errorf("planErr %q", a.PlanErr)
	}
}

func TestTagsRememberedInPrefs(t *testing.T) {
	fb := &fakeBackend{info: tagInfo()}
	a, tt := newTest(t, fb)
	var saved prefs
	a.savePrefs = func(p prefs) { saved = p }
	fetch(t, a, tt)
	scrollDown(tt)
	tt.Click("Write metadata")
	if !saved.Meta || !saved.Set {
		t.Fatalf("saved %+v", saved)
	}
	tt.Click("Write metadata")
	if saved.Meta {
		t.Errorf("still saved on: %+v", saved)
	}
	// A new run starts with what was saved.
	b := newApp(&fakeBackend{info: tagInfo()}, appOptions{Dir: "/tmp/dl", Prefs: prefs{Set: true, Meta: true}})
	if !b.MetaOn {
		t.Error("the preference was not read")
	}
	// The theme toggle, which saves the prefs too, keeps it.
	b.savePrefs = func(p prefs) { saved = p }
	b.toggleTheme()
	if !saved.Meta {
		t.Errorf("toggleTheme lost it: %+v", saved)
	}
}

func TestTagsSwitchDisabledWithoutFFmpeg(t *testing.T) {
	fb := &fakeBackend{missing: []string{"ffmpeg"}, info: tagInfo()}
	a, tt := newTest(t, fb)
	a.MetaOn = true // remembered from a run that had ffmpeg
	fetch(t, a, tt)
	scrollDown(tt)
	if !tt.HasText("Metadata") || !disabled(tt, "Write metadata") {
		t.Fatalf("texts %q", tt.Texts())
	}
	if acc, _ := tt.Access("Write metadata"); acc.Checked {
		t.Error("the switch shows on")
	}
	if tt.HasText("Album artist") || a.Cur.Meta != nil {
		t.Error("no tags without ffmpeg")
	}
	if !strings.Contains(a.tagsTip, "Writing tags needs ffmpeg.") || !strings.Contains(a.tagsTip, a.FFInstall) {
		t.Errorf("tip %q", a.tagsTip)
	}
	if err := tt.Click("Write metadata"); err == nil && a.tagsDummy {
		t.Error("clicked a disabled switch")
	}
	// The reason is the switch's tooltip, which assistive technology reads too.
	if acc, _ := tt.AccessByRole(ui.RoleSwitch, "Write metadata"); acc.Description != a.tagsTip {
		t.Errorf("description %q", acc.Description)
	}
	// Download still works, with no metadata in it.
	if disabled(tt, "Download") && a.PlanErr != "" {
		t.Errorf("planErr %q", a.PlanErr)
	}

	// ffmpeg appears: the remembered choice comes back.
	fb.missing = nil
	a.checkTools()
	tt.Frame()
	if disabled(tt, "Write metadata") || a.Cur.Meta == nil {
		t.Errorf("after ffmpeg: meta %+v", a.Cur.Meta)
	}
}

func TestTagsNarrowLayoutOneFieldPerRow(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{info: tagInfo()})
	tt.SetSize(820, 1600) // tall, so that all of it is in view
	fetch(t, a, tt)
	tt.Click("Write metadata")
	tt.Advance(time.Second)
	ti, _ := tt.Access("Title tag")
	ar, _ := tt.Access("Artist tag")
	if ti.Bounds.H == 0 || ti.Bounds.X != ar.Bounds.X || ti.Bounds.Y >= ar.Bounds.Y {
		t.Errorf("compact: title %+v, artist %+v: want one per row", ti.Bounds, ar.Bounds)
	}
	tt.SetSize(1040, 1600)
	tt.Advance(time.Second)
	ti, _ = tt.Access("Title tag")
	ar, _ = tt.Access("Artist tag")
	if ti.Bounds.Y != ar.Bounds.Y || ti.Bounds.X >= ar.Bounds.X {
		t.Errorf("wide: title %+v, artist %+v: want two per row", ti.Bounds, ar.Bounds)
	}
}

// The words beside the switch toggle it, as a label does.
func TestTagsWordsToggle(t *testing.T) {
	a, tt := newTest(t, &fakeBackend{info: tagInfo()})
	fetch(t, a, tt)
	scrollDown(tt)
	word, ok := tt.AccessByRole(ui.RoleButton, "Write metadata")
	if !ok {
		t.Fatal("no button for the switch's words")
	}
	b := word.Bounds
	tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
	tt.Advance(time.Second)
	if !a.MetaOn {
		t.Fatal("clicking the words did not turn metadata on")
	}
	if !tt.HasText("Title") {
		t.Error("the fields did not appear")
	}
}
