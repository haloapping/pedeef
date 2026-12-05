package main

import (
	"image"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func demoApp() *app {
	return &app{
		mode: modeMerge,
		mergeFiles: []sourceFile{
			{ID: 1, Path: "/tmp/first.pdf", Name: "first.pdf", Pages: 2, Size: 3 * 1024},
			{ID: 2, Path: "/tmp/second.pdf", Name: "second.pdf", Pages: 4, Size: 5 * 1024},
		},
		nextID: 2,
	}
}

func TestEmptyMergeView(t *testing.T) {
	a := &app{}
	tt := ui.NewTester(a.view, 980, 700)
	for _, text := range []string{"Merge files", "Drop files here", "Choose files", "On-device"} {
		if !tt.HasText(text) {
			t.Errorf("empty view is missing %q; it has %q", text, tt.Texts())
		}
	}
}

func TestSwitchModesKeepsEachModeState(t *testing.T) {
	a := demoApp()
	tt := ui.NewTester(a.view, 980, 700)
	if !tt.HasText("first.pdf") {
		t.Fatalf("merge list missing; texts %q", tt.Texts())
	}
	if err := tt.Click("Split"); err != nil {
		t.Fatal(err)
	}
	if a.mode != modeSplit {
		t.Fatalf("mode = %d, want split", a.mode)
	}
	if !tt.HasText("Drop a PDF here") {
		t.Fatalf("split empty state missing; texts %q", tt.Texts())
	}
	if err := tt.Click("Merge"); err != nil {
		t.Fatal(err)
	}
	if a.mode != modeMerge || !tt.HasText("first.pdf") {
		t.Fatalf("merge state was lost; mode %d, texts %q", a.mode, tt.Texts())
	}
}

func TestMergeFooterDisabledWithOneFile(t *testing.T) {
	a := demoApp()
	a.mergeFiles = a.mergeFiles[:1]
	tt := ui.NewTester(a.view, 980, 700)
	button, ok := tt.AccessByRole(ui.RoleButton, "Preview & merge")
	if !ok {
		t.Fatalf("merge button not found; texts %q", tt.Texts())
	}
	if !button.Disabled {
		t.Error("merge button is enabled with one PDF")
	}
	if !tt.HasText("Add one more file to merge") {
		t.Errorf("single-file hint missing; texts %q", tt.Texts())
	}
}

func TestSplitRangeValidationAndFooter(t *testing.T) {
	a := &app{
		mode:       modeSplit,
		splitFile:  &sourceFile{Path: "/tmp/report.pdf", Name: "report.pdf", Pages: 3, Size: 1024},
		splitMode:  splitCustomRanges,
		rangeInput: "1-2, 9",
	}
	tt := ui.NewTester(a.view, 980, 700)
	if !containsSetting(tt.Texts(), "out of range") {
		t.Fatalf("range error not shown; texts %q", tt.Texts())
	}
	button, ok := tt.AccessByRole(ui.RoleButton, "Split to ZIP")
	if !ok {
		t.Fatalf("split button not found; texts %q", tt.Texts())
	}
	if !button.Disabled {
		t.Error("split button is enabled for an invalid range")
	}

	a.rangeInput = "1-2, 3"
	tt.Frame()
	button, ok = tt.AccessByRole(ui.RoleButton, "Split to ZIP")
	if !ok {
		t.Fatalf("split button not found after fixing ranges; texts %q", tt.Texts())
	}
	if button.Disabled {
		t.Errorf("split button stayed disabled for a valid range; texts %q", tt.Texts())
	}
	if !tt.HasText("2 PDFs · 3 pages") {
		t.Errorf("valid range summary missing; texts %q", tt.Texts())
	}
}

func containsSetting(texts []string, part string) bool {
	for _, text := range texts {
		if strings.Contains(text, part) {
			return true
		}
	}
	return false
}

func TestMinimumWindowRendersAllStates(t *testing.T) {
	a := &app{}
	tt := ui.NewTester(a.view, 760, 560)
	if box, ok := tt.Find("Choose files"); !ok || box.W <= 0 {
		t.Fatalf("empty choose button not visible at minimum size: %+v %v", box, ok)
	}
	a = demoApp()
	a.mergeFiles = a.mergeFiles[:1]
	tt = ui.NewTester(a.view, 760, 560)
	if box, ok := tt.Find("Add another PDF"); ok && box.W <= 0 {
		t.Error("toolbar action is not visible at minimum size")
	}
	a.splitFile = &sourceFile{Path: "/tmp/report.pdf", Name: "report.pdf", Pages: 3}
	a.splitMode = splitEveryPage
	a.mode = modeSplit
	tt = ui.NewTester(a.view, 760, 560)
	if !tt.HasText("Creates 3 PDFs in one ZIP archive, one file for each page.") {
		t.Errorf("split options missing at minimum size; texts %q", tt.Texts())
	}
	tt.SetDark(true)
	tt.Frame()
	if !tt.HasText("Split to ZIP") {
		t.Errorf("dark mode lost the split action; texts %q", tt.Texts())
	}
}

func TestEveryButtonHasAName(t *testing.T) {
	a := demoApp()
	tt := ui.NewTester(a.view, 980, 700)
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "" {
			t.Errorf("button at %+v has no accessible name", info.Bounds)
		}
	}
}

func TestReorderMerge(t *testing.T) {
	a := demoApp()
	a.mergeFiles = append(a.mergeFiles, sourceFile{ID: 3, Name: "third.pdf"})
	a.reorderMerge([]int{0}, 2) // before the row that was at index 2
	if got := names(a.mergeFiles); got != "second.pdf,first.pdf,third.pdf" {
		t.Errorf("after moving the first row = %s", got)
	}
	a.reorderMerge([]int{2}, 0)
	if got := names(a.mergeFiles); got != "third.pdf,second.pdf,first.pdf" {
		t.Errorf("after moving the last row = %s", got)
	}
	a.moveMerge(1, 1)
	if got := names(a.mergeFiles); got != "third.pdf,first.pdf,second.pdf" {
		t.Errorf("after swapping down = %s", got)
	}
	a.removeMerge(1)
	if got := names(a.mergeFiles); got != "third.pdf,second.pdf" {
		t.Errorf("after removing = %s", got)
	}
}

func names(files []sourceFile) string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.Name
	}
	return strings.Join(out, ",")
}

func TestEnsurePDFExtension(t *testing.T) {
	tests := map[string]string{
		"/tmp/report":     "/tmp/report.pdf",
		"/tmp/report.pdf": "/tmp/report.pdf",
		"/tmp/report.PDF": "/tmp/report.PDF",
		"/tmp/report.txt": "/tmp/report.txt.pdf",
	}
	for input, want := range tests {
		if got := ensurePDFExtension(input); got != want {
			t.Errorf("ensurePDFExtension(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSplitEmptyStateMentionsZIP(t *testing.T) {
	a := &app{mode: modeSplit}
	tt := ui.NewTester(a.view, 980, 700)
	if !tt.HasText("Choose one file; its pages will be saved in a ZIP archive.") {
		t.Errorf("split empty state does not mention the archive; texts %q", tt.Texts())
	}
}

func TestSplitRangesEveryPage(t *testing.T) {
	a := &app{
		splitFile: &sourceFile{Path: "/tmp/report.pdf", Name: "report.pdf", Pages: 3},
		splitMode: splitEveryPage,
	}
	ranges, err := a.splitRanges()
	if err != nil {
		t.Fatal(err)
	}
	if got := rangesPageCount(ranges); got != 3 {
		t.Errorf("every-page plan has %d pages, want 3", got)
	}
}

func TestMergeViewShowsMixedFileKinds(t *testing.T) {
	a := &app{
		mode: modeMerge,
		mergeFiles: []sourceFile{
			{ID: 1, Path: "/tmp/report.pdf", Name: "report.pdf", Kind: kindPDF, Pages: 2, Size: 1024},
			{ID: 2, Path: "/tmp/brief.docx", Name: "brief.docx", Kind: kindWord, Size: 2048},
			{ID: 3, Path: "/tmp/photo.png", Name: "photo.png", Kind: kindImage, Size: 4096},
		},
	}
	tt := ui.NewTester(a.view, 980, 700)
	for _, text := range []string{
		"PDF · 2 pages · 1.0 KB",
		"Word document · 2.0 KB",
		"Image · 4.0 KB",
		"3 files · 7.0 KB",
		"Preview & merge",
	} {
		if !tt.HasText(text) {
			t.Errorf("mixed merge view is missing %q; texts %q", text, tt.Texts())
		}
	}
}

func TestPreviewView(t *testing.T) {
	a := demoApp()
	a.preview = &preparedMerge{
		entries: []previewEntry{
			{File: a.mergeFiles[0], Pages: 2, StartPage: 1},
			{File: a.mergeFiles[1], Pages: 4, StartPage: 3},
		},
		pages: 6,
	}
	tt := ui.NewTester(a.view, 980, 700)
	for _, text := range []string{
		"Merge preview",
		"One PDF · 6 pages",
		"2 files · 8.0 KB",
		"Pages 1-2",
		"Pages 3-6",
		"Open PDF preview",
		"Back",
		"Merge & Save",
		"6 pages · 2 files",
	} {
		if !tt.HasText(text) {
			t.Errorf("preview is missing %q; texts %q", text, tt.Texts())
		}
	}
}

func TestPreviewBackClearsState(t *testing.T) {
	a := demoApp()
	a.preview = &preparedMerge{}
	a.closePreview()
	if a.preview != nil {
		t.Fatal("preview was not cleared")
	}
}

func TestPreviewReorderUpdatesPathsAndRanges(t *testing.T) {
	a := demoApp()
	a.mergeFiles = append(a.mergeFiles, sourceFile{
		ID: 3, Path: "/tmp/third.pdf", Name: "third.pdf", Pages: 1, Size: 1024,
	})
	a.preview = &preparedMerge{
		entries: []previewEntry{
			{File: a.mergeFiles[0], Pages: 2, StartPage: 1},
			{File: a.mergeFiles[1], Pages: 4, StartPage: 3},
			{File: a.mergeFiles[2], Pages: 1, StartPage: 7},
		},
		pdfPaths: []string{a.mergeFiles[0].Path, a.mergeFiles[1].Path, a.mergeFiles[2].Path},
		pages:    7,
	}
	tt := ui.NewTester(a.view, 980, 700)
	if a.previewList.Reorder == nil {
		t.Fatal("preview rows are not draggable")
	}
	a.previewList.Reorder([]int{0}, 3)
	tt.Frame()

	if got := previewNames(a.preview); got != "second.pdf,third.pdf,first.pdf" {
		t.Errorf("preview order after drag = %s", got)
	}
	if got, want := strings.Join(a.preview.pdfPaths, ","), "/tmp/second.pdf,/tmp/third.pdf,/tmp/first.pdf"; got != want {
		t.Errorf("prepared PDF order = %s, want %s", got, want)
	}
	if got := names(a.mergeFiles); got != "second.pdf,third.pdf,first.pdf" {
		t.Errorf("merge list order after preview drag = %s", got)
	}
	for _, text := range []string{"Pages 1-4", "Page 5", "Pages 6-7"} {
		if !tt.HasText(text) {
			t.Errorf("reordered preview is missing %q; texts %q", text, tt.Texts())
		}
	}
}

func previewNames(p *preparedMerge) string {
	out := make([]string, len(p.entries))
	for i, entry := range p.entries {
		out[i] = entry.File.Name
	}
	return strings.Join(out, ",")
}

func TestPreviewDragReorderWithPointer(t *testing.T) {
	a := demoApp()
	a.preview = &preparedMerge{
		entries: []previewEntry{
			{File: a.mergeFiles[0], Pages: 2, StartPage: 1},
			{File: a.mergeFiles[1], Pages: 4, StartPage: 3},
		},
		pdfPaths: []string{a.mergeFiles[0].Path, a.mergeFiles[1].Path},
		pages:    6,
	}
	tt := ui.NewTester(a.view, 980, 700)
	first, ok := tt.Find("first.pdf")
	if !ok {
		t.Fatalf("first preview row missing; texts %q", tt.Texts())
	}
	second, ok := tt.Find("second.pdf")
	if !ok {
		t.Fatalf("second preview row missing; texts %q", tt.Texts())
	}
	// Drag the first row to the bottom of the second, which places it after.
	tt.Press(first.X, first.Y+first.H/2)
	for k := 1; k <= 4; k++ {
		f := float32(k) / 4
		tt.Move(first.X+(second.X-first.X)*f, first.Y+first.H/2+(second.Y+second.H-first.Y-first.H/2)*f)
	}
	tt.Release(second.X, second.Y+second.H)
	tt.Frame()
	if got := previewNames(a.preview); got != "second.pdf,first.pdf" {
		t.Errorf("preview order after pointer drag = %s", got)
	}
	if got := strings.Join(a.preview.pdfPaths, ","); got != "/tmp/second.pdf,/tmp/first.pdf" {
		t.Errorf("prepared path order after pointer drag = %s", got)
	}
	if got := names(a.mergeFiles); got != "second.pdf,first.pdf" {
		t.Errorf("merge list order after pointer drag = %s", got)
	}
}

func TestMergeListDragReorderWithPointer(t *testing.T) {
	a := demoApp()
	tt := ui.NewTester(a.view, 980, 700)
	first, ok := tt.Find("first.pdf")
	if !ok {
		t.Fatalf("first merge row missing; texts %q", tt.Texts())
	}
	second, ok := tt.Find("second.pdf")
	if !ok {
		t.Fatalf("second merge row missing; texts %q", tt.Texts())
	}
	tt.Press(first.X, first.Y+first.H/2)
	for k := 1; k <= 4; k++ {
		f := float32(k) / 4
		tt.Move(first.X+(second.X-first.X)*f, first.Y+first.H/2+(second.Y+second.H-first.Y-first.H/2)*f)
	}
	tt.Release(second.X, second.Y+second.H)
	tt.Frame()
	if got := names(a.mergeFiles); got != "second.pdf,first.pdf" {
		t.Errorf("merge order after pointer drag = %s", got)
	}
}

func testEditBitmap(t *testing.T) *ui.Bitmap {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 306, 396))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	return ui.NewBitmap(img)
}

func testEditApp(t *testing.T) *app {
	t.Helper()
	return &app{
		mode: modeEdit,
		edit: &editState{
			path:   "/tmp/report.pdf",
			name:   "report.pdf",
			pages:  []pageGeometry{{DisplayW: 612, DisplayH: 792}},
			bitmap: testEditBitmap(t),
			overlays: []*editOverlay{
				{ID: 1, Page: 0, Kind: textOverlay, Text: "OverlayText", FontSize: 18, X: 0.2, Y: 0.3},
				{ID: 2, Page: 0, Kind: imageOverlay, X: 0.6, Y: 0.7, W: 0.2, H: 0.1, ImagePath: "/tmp/signature.png"},
			},
		},
	}
}

func TestEditEmptyView(t *testing.T) {
	a := &app{mode: modeEdit}
	tt := ui.NewTester(a.view, 980, 700)
	for _, text := range []string{"Edit", "Edit a PDF", "Choose PDF", "stays unchanged"} {
		if !tt.HasText(text) {
			t.Errorf("empty edit view is missing %q; texts %q", text, tt.Texts())
		}
	}
}

func TestEditViewAndDragOverlay(t *testing.T) {
	a := testEditApp(t)
	tt := ui.NewTester(a.view, 980, 700)
	for _, text := range []string{"report.pdf", "Page 1 / 1", "Add text", "Add image / signature", "OverlayText", "Save edited PDF"} {
		if !tt.HasText(text) {
			t.Errorf("edit view is missing %q; texts %q", text, tt.Texts())
		}
	}
	before := a.edit.overlays[0].X
	from, ok := tt.Find("OverlayText")
	if !ok {
		t.Fatalf("overlay text not found; texts %q", tt.Texts())
	}
	tt.Press(from.X, from.Y+from.H/2)
	tt.Move(from.X+30, from.Y+from.H/2+10)
	tt.Release(from.X+30, from.Y+from.H/2+10)
	tt.Frame()
	if a.edit.overlays[0].X <= before {
		t.Errorf("overlay X after drag = %v, want more than %v", a.edit.overlays[0].X, before)
	}
}

func TestEditViewSelectedProperties(t *testing.T) {
	a := testEditApp(t)
	a.edit.selected = a.edit.overlays[0]
	tt := ui.NewTester(a.view, 980, 700)
	for _, text := range []string{"Text overlay", "Font size", "Remove overlay", "Layout is preserved"} {
		if !tt.HasText(text) {
			t.Errorf("selected edit view is missing %q; texts %q", text, tt.Texts())
		}
	}
}

func TestEditFooterCounts(t *testing.T) {
	a := testEditApp(t)
	tt := ui.NewTester(a.view, 980, 700)
	if !tt.HasText("2 overlays on this page · 2 overlays total") {
		t.Errorf("edit footer missing count; texts %q", tt.Texts())
	}
}

func TestEditViewAtMinimumSize(t *testing.T) {
	a := testEditApp(t)
	tt := ui.NewTester(a.view, 760, 560)
	for _, label := range []string{"Add text", "Add image / signature", "Save edited PDF"} {
		if box, ok := tt.Find(label); !ok || box.W <= 0 || box.H <= 0 {
			t.Errorf("%q is not visible at the minimum size: %+v, %v", label, box, ok)
		}
	}
}

func TestEditImageResize(t *testing.T) {
	a := testEditApp(t)
	a.edit.selected = a.edit.overlays[1]
	before := a.edit.selected.W
	a.resizeEditImage(true)
	if a.edit.selected.W <= before {
		t.Errorf("image width after larger = %v, want more than %v", a.edit.selected.W, before)
	}
	a.resizeEditImage(false)
	if a.edit.selected.W >= before+0.01 {
		t.Errorf("image width after smaller = %v, want about %v", a.edit.selected.W, before)
	}
}

func TestEditAddAndDeleteText(t *testing.T) {
	a := testEditApp(t)
	before := len(a.edit.overlays)
	a.addEditText()
	if len(a.edit.overlays) != before+1 {
		t.Fatalf("overlays after add = %d, want %d", len(a.edit.overlays), before+1)
	}
	added := a.edit.overlays[len(a.edit.overlays)-1]
	if a.edit.selected != added || added.Text == "" {
		t.Errorf("new text overlay = %+v, selected %+v", added, a.edit.selected)
	}
	a.deleteEditOverlay()
	if len(a.edit.overlays) != before || a.edit.selected != nil {
		t.Errorf("overlays after delete = %d, selected %+v", len(a.edit.overlays), a.edit.selected)
	}
}

func TestEditImageOverlayDrag(t *testing.T) {
	a := testEditApp(t)
	tt := ui.NewTester(a.view, 980, 700)
	target, ok := tt.Find("Image or signature overlay")
	if !ok {
		t.Fatalf("image overlay not found; texts %q", tt.Texts())
	}
	before := a.edit.overlays[1].X
	tt.Press(target.X+target.W/2, target.Y+target.H/2)
	tt.Move(target.X+target.W/2+20, target.Y+target.H/2+8)
	tt.Release(target.X+target.W/2+20, target.Y+target.H/2+8)
	tt.Frame()
	if a.edit.overlays[1].X <= before {
		t.Errorf("image overlay X after drag = %v, want more than %v", a.edit.overlays[1].X, before)
	}
}

func TestAttributionFooter(t *testing.T) {
	a := demoApp()
	tt := ui.NewTester(a.view, 980, 700)
	for _, text := range []string{"Made with ❤️ by", "haloapping", "+ Anak Intern"} {
		if !tt.HasText(text) {
			t.Errorf("attribution footer is missing %q; texts %q", text, tt.Texts())
		}
	}
	if err := tt.Click("haloapping"); err != nil {
		t.Fatal(err)
	}
	urls := tt.OpenedURLs()
	if len(urls) != 1 || urls[0] != "https://haloapping.onrender.com" {
		t.Fatalf("opened URLs = %q", urls)
	}
}
