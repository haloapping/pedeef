package main

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func demoApp() *app {
	return &app{
		mode: modeMerge,
		mergeFiles: []pdfFile{
			{ID: 1, Path: "/tmp/first.pdf", Name: "first.pdf", Pages: 2, Size: 3 * 1024},
			{ID: 2, Path: "/tmp/second.pdf", Name: "second.pdf", Pages: 4, Size: 5 * 1024},
		},
		nextID: 2,
	}
}

func TestEmptyMergeView(t *testing.T) {
	a := &app{}
	tt := ui.NewTester(a.view, 980, 700)
	for _, text := range []string{"Merge PDFs", "Drop PDFs here", "Choose PDFs", "On-device"} {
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

func TestMergeFooterDisabledWithOnePDF(t *testing.T) {
	a := demoApp()
	a.mergeFiles = a.mergeFiles[:1]
	tt := ui.NewTester(a.view, 980, 700)
	button, ok := tt.AccessByRole(ui.RoleButton, "Merge PDFs")
	if !ok {
		t.Fatalf("merge button not found; texts %q", tt.Texts())
	}
	if !button.Disabled {
		t.Error("merge button is enabled with one PDF")
	}
	if !tt.HasText("Add one more PDF to merge") {
		t.Errorf("single-file hint missing; texts %q", tt.Texts())
	}
}

func TestSplitRangeValidationAndFooter(t *testing.T) {
	a := &app{
		mode:       modeSplit,
		splitFile:  &pdfFile{Path: "/tmp/report.pdf", Name: "report.pdf", Pages: 3, Size: 1024},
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
	if box, ok := tt.Find("Choose PDFs"); !ok || box.W <= 0 {
		t.Fatalf("empty choose button not visible at minimum size: %+v %v", box, ok)
	}
	a = demoApp()
	a.mergeFiles = a.mergeFiles[:1]
	tt = ui.NewTester(a.view, 760, 560)
	if box, ok := tt.Find("Add another PDF"); ok && box.W <= 0 {
		t.Error("toolbar action is not visible at minimum size")
	}
	a.splitFile = &pdfFile{Path: "/tmp/report.pdf", Name: "report.pdf", Pages: 3}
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
	a.mergeFiles = append(a.mergeFiles, pdfFile{ID: 3, Name: "third.pdf"})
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

func names(files []pdfFile) string {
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
		splitFile: &pdfFile{Path: "/tmp/report.pdf", Name: "report.pdf", Pages: 3},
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
