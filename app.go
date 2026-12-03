package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	modeMerge = iota
	modeSplit
)

const (
	splitEveryPage = iota
	splitCustomRanges
)

type pdfFile struct {
	ID    int
	Path  string
	Name  string
	Pages int
	Size  int64
}

type feedbackKind int

const (
	feedbackError feedbackKind = iota
	feedbackSuccess
)

type feedback struct {
	Kind   feedbackKind
	Title  string
	Detail string
	Reveal string
}

type jobStatus struct {
	mu    sync.Mutex
	stage string
	done  int
	total int
}

func (j *jobStatus) set(stage string, done, total int) {
	j.mu.Lock()
	j.stage, j.done, j.total = stage, done, total
	j.mu.Unlock()
}

func (j *jobStatus) snapshot() (string, int, int) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.stage, j.done, j.total
}

type app struct {
	win *mygo.Window

	mode int

	mergeFiles []pdfFile
	mergeList  ui.ListState
	nextID     int

	splitFile  *pdfFile
	splitMode  int
	rangeInput string

	busy              bool
	job               *jobStatus
	feedback          *feedback
	announcedFeedback *feedback
}

var pdfFilter = mygo.FileFilter{
	Name:       "PDF documents",
	Extensions: []string{"pdf"},
	MIMETypes:  []string{"application/pdf"},
}

var zipFilter = mygo.FileFilter{
	Name:       "ZIP archive",
	Extensions: []string{"zip"},
	MIMETypes:  []string{"application/zip"},
}

// --- Actions ------------------------------------------------------------

func (a *app) startJob(stage string) *jobStatus {
	if a.busy || a.win == nil {
		return nil
	}
	a.busy = true
	a.feedback = nil
	a.job = &jobStatus{stage: stage}
	return a.job
}

func (a *app) finishJob(job *jobStatus, apply func()) {
	if a.win == nil {
		return
	}
	a.win.Update(func() {
		if a.job != job {
			return
		}
		a.job = nil
		a.busy = false
		if apply != nil {
			apply()
		}
	})
}

func (a *app) reportProgress(job *jobStatus) Progress {
	last := time.Time{}
	window := a.win
	return func(stage string, done, total int) {
		job.set(stage, done, total)
		now := time.Now()
		if now.Sub(last) >= 80*time.Millisecond || (total > 0 && done >= total) {
			last = now
			if window != nil {
				window.Invalidate()
			}
		}
	}
}

func (a *app) openFiles(mode int) {
	if a.busy || a.win == nil {
		return
	}
	job := a.startJob("Choose PDFs")
	if job == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   a.win,
			Title:    "Choose PDF files",
			Filters:  []mygo.FileFilter{pdfFilter},
			Multiple: mode == modeMerge,
		})
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't open the file picker", Detail: err.Error()}
			})
			return
		}
		if len(paths) == 0 {
			a.finishJob(job, nil)
			return
		}
		a.loadPaths(job, mode, paths)
	}()
}

func (a *app) acceptDropped(paths []string, mode int) {
	if a.busy || a.win == nil || len(paths) == 0 {
		return
	}
	job := a.startJob("Reading PDFs")
	if job == nil {
		return
	}
	go a.loadPaths(job, mode, paths)
}

func (a *app) loadPaths(job *jobStatus, mode int, paths []string) {
	var added []pdfFile
	var problems []string
	for i, path := range paths {
		job.set(fmt.Sprintf("Reading file %d of %d", i+1, len(paths)), i, len(paths))
		if a.win != nil {
			a.win.Invalidate()
		}
		file, err := inspectPDF(path)
		if err != nil {
			problems = append(problems, friendlyReadError(filepath.Base(path), err))
			continue
		}
		added = append(added, file)
	}
	a.finishJob(job, func() {
		if mode == modeMerge {
			for i := range added {
				a.nextID++
				added[i].ID = a.nextID
			}
			a.mergeFiles = append(a.mergeFiles, added...)
		} else if len(added) > 0 {
			file := added[0]
			a.nextID++
			file.ID = a.nextID
			a.splitFile = &file
			if len(added) > 1 || len(paths) > 1 {
				problems = append([]string{fmt.Sprintf("Split opens one PDF at a time; %s was opened.", file.Name)}, problems...)
			}
		}
		a.setProblems("Some files couldn't be added", problems)
	})
}

func (a *app) setProblems(title string, problems []string) {
	if len(problems) == 0 {
		return
	}
	if len(problems) == 1 {
		a.feedback = &feedback{Kind: feedbackError, Title: title, Detail: problems[0]}
		return
	}
	detail := problems[0]
	if len(problems) > 2 {
		detail = fmt.Sprintf("%s\n%s\nand %d more.", problems[0], problems[1], len(problems)-2)
	} else {
		detail = fmt.Sprintf("%s\n%s", problems[0], problems[1])
	}
	a.feedback = &feedback{Kind: feedbackError, Title: title, Detail: detail}
}

func inspectPDF(path string) (pdfFile, error) {
	info, err := os.Stat(path)
	if err != nil {
		return pdfFile{}, err
	}
	if info.IsDir() {
		return pdfFile{}, fmt.Errorf("it is a folder, not a PDF")
	}
	doc, err := Inspect(path)
	if err != nil {
		return pdfFile{}, err
	}
	return pdfFile{
		Path:  path,
		Name:  filepath.Base(path),
		Pages: doc.Pages,
		Size:  info.Size(),
	}, nil
}

func friendlyReadError(name string, err error) string {
	switch {
	case errors.Is(err, ErrEncrypted):
		return name + " is password-protected. Remove its password and try again."
	case errors.Is(err, ErrUnsupported):
		return name + " uses a PDF feature this app can't read. Try exporting it again from the app that made it."
	case errors.Is(err, ErrCorrupt):
		return name + " is damaged or isn't a PDF."
	case errors.Is(err, os.ErrPermission):
		return name + " can't be read because of file permissions."
	default:
		return fmt.Sprintf("%s couldn't be opened. %v", name, err)
	}
}

func (a *app) beginMerge() {
	if a.busy || len(a.mergeFiles) < 2 || a.win == nil {
		return
	}
	paths := make([]string, len(a.mergeFiles))
	for i, file := range a.mergeFiles {
		paths[i] = file.Path
	}
	defaultName := filepath.Join(filepath.Dir(a.mergeFiles[0].Path), "merged.pdf")
	job := a.startJob("Choose where to save")
	if job == nil {
		return
	}
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      a.win,
			Title:       "Merge PDFs",
			DefaultPath: defaultName,
			Filters:     []mygo.FileFilter{pdfFilter},
			ButtonLabel: "Merge",
		})
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't open the save dialog", Detail: err.Error()}
			})
			return
		}
		if strings.TrimSpace(path) == "" {
			a.finishJob(job, nil)
			return
		}
		path = ensurePDFExtension(path)
		progress := a.reportProgress(job)
		progress("Merging PDFs", 0, 0)
		res, err := Merge(paths, path, progress)
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't merge the PDFs", Detail: friendlyOperationError(err)}
			})
			return
		}
		a.finishJob(job, func() {
			a.feedback = &feedback{
				Kind:   feedbackSuccess,
				Title:  fmt.Sprintf("Merged %s", plural(len(paths), "PDF", "PDFs")),
				Detail: fmt.Sprintf("%s · %s · %s", plural(res.Pages, "page", "pages"), filepath.Base(path), formatBytes(res.Bytes)),
				Reveal: path,
			}
		})
	}()
}

func (a *app) splitRanges() ([]PageRange, error) {
	if a.splitFile == nil {
		return nil, fmt.Errorf("choose a PDF first")
	}
	if a.splitMode == splitEveryPage {
		return PageRanges(a.splitFile.Pages), nil
	}
	return parseRanges(a.rangeInput, a.splitFile.Pages)
}

func (a *app) beginSplit() {
	if a.busy || a.splitFile == nil || a.win == nil {
		return
	}
	ranges, err := a.splitRanges()
	if err != nil {
		a.feedback = &feedback{Kind: feedbackError, Title: "Check the page ranges", Detail: err.Error()}
		return
	}
	source := a.splitFile.Path
	base := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))
	if base == "" {
		base = "document"
	}
	defaultPath := filepath.Join(filepath.Dir(source), base+" - split.zip")
	job := a.startJob("Choose where to save the ZIP")
	if job == nil {
		return
	}
	go func() {
		archivePath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      a.win,
			Title:       "Save split PDFs as a ZIP archive",
			DefaultPath: defaultPath,
			Filters:     []mygo.FileFilter{zipFilter},
			ButtonLabel: "Save ZIP",
		})
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't open the save dialog", Detail: err.Error()}
			})
			return
		}
		if strings.TrimSpace(archivePath) == "" {
			a.finishJob(job, nil)
			return
		}
		archivePath = ensureZIPExtension(archivePath)
		progress := a.reportProgress(job)
		progress("Splitting PDF into ZIP", 0, 0)
		res, err := SplitArchive(source, archivePath, ranges, progress)
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't split the PDF", Detail: friendlyOperationError(err)}
			})
			return
		}
		a.finishJob(job, func() {
			a.feedback = &feedback{
				Kind:   feedbackSuccess,
				Title:  fmt.Sprintf("Created %s in a ZIP archive", plural(len(res.Entries), "PDF", "PDFs")),
				Detail: fmt.Sprintf("%s · %s · %s", plural(res.Pages, "page", "pages"), formatBytes(res.Bytes), filepath.Base(archivePath)),
				Reveal: archivePath,
			}
		})
	}()
}

func (a *app) dismissFeedback() {
	a.feedback = nil
}

func (a *app) revealFeedbackFile() {
	if a.feedback == nil || a.feedback.Reveal == "" {
		return
	}
	mygo.Shell.ShowItemInFolder(a.feedback.Reveal)
}

func (a *app) clearMerge() {
	if a.busy {
		return
	}
	a.mergeFiles = nil
	a.mergeList = ui.ListState{}
}

func (a *app) removeMerge(index int) {
	if a.busy || index < 0 || index >= len(a.mergeFiles) {
		return
	}
	a.mergeFiles = append(a.mergeFiles[:index], a.mergeFiles[index+1:]...)
}

func (a *app) moveMerge(index, delta int) {
	if a.busy {
		return
	}
	to := index + delta
	if index < 0 || index >= len(a.mergeFiles) || to < 0 || to >= len(a.mergeFiles) {
		return
	}
	a.mergeFiles[index], a.mergeFiles[to] = a.mergeFiles[to], a.mergeFiles[index]
}

func (a *app) reorderMerge(rows []int, to int) {
	if a.busy || len(rows) == 0 || len(a.mergeFiles) == 0 {
		return
	}
	from := rows[0]
	if from < 0 || from >= len(a.mergeFiles) || to < 0 || to > len(a.mergeFiles) {
		return
	}
	item := a.mergeFiles[from]
	next := append([]pdfFile(nil), a.mergeFiles[:from]...)
	next = append(next, a.mergeFiles[from+1:]...)
	if to > from {
		to--
	}
	if to < 0 {
		to = 0
	}
	if to > len(next) {
		to = len(next)
	}
	next = append(next, pdfFile{})
	copy(next[to+1:], next[to:])
	next[to] = item
	a.mergeFiles = next
}

func (a *app) clearSplit() {
	if a.busy {
		return
	}
	a.splitFile = nil
	a.rangeInput = ""
	a.splitMode = splitEveryPage
	a.feedback = nil
}

func (a *app) totalMergePages() int {
	total := 0
	for _, file := range a.mergeFiles {
		total += file.Pages
	}
	return total
}

func (a *app) totalMergeBytes() int64 {
	var total int64
	for _, file := range a.mergeFiles {
		total += file.Size
	}
	return total
}

func ensurePDFExtension(path string) string {
	if strings.EqualFold(filepath.Ext(path), ".pdf") {
		return path
	}
	return path + ".pdf"
}

func ensureZIPExtension(path string) string {
	if strings.EqualFold(filepath.Ext(path), ".zip") {
		return path
	}
	return path + ".zip"
}

func friendlyOperationError(err error) string {
	switch {
	case errors.Is(err, ErrEncrypted):
		return "One of the PDFs is password-protected. Remove its password and try again."
	case errors.Is(err, ErrUnsupported):
		return "One of the PDFs uses a feature this app can't write. Try exporting that PDF again."
	case errors.Is(err, ErrCorrupt):
		return "One of the PDFs is damaged or isn't a PDF."
	case errors.Is(err, os.ErrPermission):
		return "The file or folder can't be written because of file permissions."
	case errors.Is(err, os.ErrNotExist):
		return "A source PDF or the destination folder no longer exists."
	default:
		return err.Error()
	}
}
