package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type editOverlay struct {
	ID        int
	Page      int
	Kind      overlayKind
	Text      string
	FontSize  float64
	X, Y      float64
	W, H      float64
	ImagePath string
	Image     *ui.Bitmap
}

type editState struct {
	path     string
	name     string
	pages    []pageGeometry
	page     int
	overlays []*editOverlay
	selected *editOverlay
	nextID   int
	bitmap   *ui.Bitmap
}

var imageFilter = mygo.FileFilter{
	Name:       "Images and signatures",
	Extensions: []string{"png", "jpg", "jpeg", "gif"},
	MIMETypes:  []string{"image/png", "image/jpeg", "image/gif"},
}

func (a *app) openEditPDF() {
	if a.busy || a.win == nil {
		return
	}
	job := a.startJob("Choose a PDF to edit")
	if job == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  a.win,
			Title:   "Choose a PDF to edit",
			Filters: []mygo.FileFilter{pdfFilter},
		})
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't open the file picker", Detail: err.Error()}
			})
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			a.finishJob(job, nil)
			return
		}
		a.loadEditPDF(job, paths[0])
	}()
}

func (a *app) loadEditPDF(job *jobStatus, path string) {
	job.set("Reading PDF", 0, 0)
	doc, err := Open(path)
	if err != nil {
		a.finishJob(job, func() {
			a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't open the PDF", Detail: friendlyReadError(filepath.Base(path), err)}
		})
		return
	}
	pages := make([]pageGeometry, len(doc.pages))
	for i := range doc.pages {
		g, err := geometryOfPage(doc, i)
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't read the page layout", Detail: friendlyEditError(err)}
			})
			return
		}
		pages[i] = g
	}
	job.set("Rendering page 1", 0, 0)
	if a.win != nil {
		a.win.Invalidate()
	}
	png, err := renderPDFPage(path, 0)
	if err != nil {
		a.finishJob(job, func() {
			a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't show the PDF page", Detail: friendlyEditError(err)}
		})
		return
	}
	a.finishJob(job, func() {
		bitmap, err := ui.DecodeBitmap(png)
		if err != nil {
			a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't decode the page image", Detail: err.Error()}
			return
		}
		a.edit = &editState{
			path:   path,
			name:   filepath.Base(path),
			pages:  pages,
			bitmap: bitmap,
		}
		a.feedback = nil
	})
}

func (a *app) changeEditPage(delta int) {
	if a.busy || a.edit == nil || len(a.edit.pages) == 0 {
		return
	}
	next := a.edit.page + delta
	if next < 0 || next >= len(a.edit.pages) {
		return
	}
	state := a.edit
	job := a.startJob(fmt.Sprintf("Rendering page %d", next+1))
	if job == nil {
		return
	}
	go func() {
		png, err := renderPDFPage(state.path, next)
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't show that page", Detail: friendlyEditError(err)}
			})
			return
		}
		a.finishJob(job, func() {
			if a.edit != state {
				return
			}
			bitmap, err := ui.DecodeBitmap(png)
			if err != nil {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't decode the page image", Detail: err.Error()}
				return
			}
			state.page = next
			state.bitmap = bitmap
			state.selected = nil
			a.feedback = nil
		})
	}()
}

func (a *app) addEditText() {
	if a.busy || a.edit == nil {
		return
	}
	state := a.edit
	offset := 0.025 * float64(len(a.currentEditOverlays()))
	state.nextID++
	overlay := &editOverlay{
		ID:       state.nextID,
		Page:     state.page,
		Kind:     textOverlay,
		Text:     "New text",
		FontSize: 14,
		X:        clamp01(0.2 + offset),
		Y:        clamp01(0.25 + offset),
	}
	state.overlays = append(state.overlays, overlay)
	state.selected = overlay
	a.feedback = nil
}

func (a *app) addEditImage() {
	if a.busy || a.edit == nil || a.win == nil {
		return
	}
	state := a.edit
	job := a.startJob("Choose an image or signature")
	if job == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  a.win,
			Title:   "Choose an image or signature",
			Filters: []mygo.FileFilter{imageFilter},
		})
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't open the image picker", Detail: err.Error()}
			})
			return
		}
		if len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			a.finishJob(job, nil)
			return
		}
		path := paths[0]
		data, err := os.ReadFile(path)
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't read the image", Detail: err.Error()}
			})
			return
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't read the image", Detail: err.Error()}
			})
			return
		}
		a.finishJob(job, func() {
			if a.edit != state {
				return
			}
			w, h := img.Bounds().Dx(), img.Bounds().Dy()
			if w <= 0 || h <= 0 {
				a.feedback = &feedback{Kind: feedbackError, Title: "The image is empty"}
				return
			}
			geometry := state.pages[state.page]
			width := 0.3
			height := width * (geometry.DisplayW / geometry.DisplayH) * (float64(h) / float64(w))
			if height > 0.45 {
				scale := 0.45 / height
				width *= scale
				height *= scale
			}
			state.nextID++
			overlay := &editOverlay{
				ID:        state.nextID,
				Page:      state.page,
				Kind:      imageOverlay,
				X:         (1 - width) / 2,
				Y:         (1 - height) / 2,
				W:         width,
				H:         height,
				ImagePath: path,
				Image:     ui.NewBitmap(img),
			}
			state.overlays = append(state.overlays, overlay)
			state.selected = overlay
			a.feedback = nil
		})
	}()
}

func (a *app) deleteEditOverlay() {
	if a.busy || a.edit == nil || a.edit.selected == nil {
		return
	}
	state := a.edit
	for i, overlay := range state.overlays {
		if overlay == state.selected {
			state.overlays = append(state.overlays[:i], state.overlays[i+1:]...)
			break
		}
	}
	state.selected = nil
	a.feedback = nil
}

func (a *app) resizeEditImage(larger bool) {
	if a.busy || a.edit == nil || a.edit.selected == nil || a.edit.selected.Kind != imageOverlay {
		return
	}
	overlay := a.edit.selected
	factor := 1.15
	if !larger {
		factor = 1 / 1.15
	}
	width := overlay.W * factor
	height := overlay.H * factor
	if width < 0.05 || height < 0.03 || width > 0.95 || height > 0.95 {
		return
	}
	cx := overlay.X + overlay.W/2
	cy := overlay.Y + overlay.H/2
	overlay.W, overlay.H = width, height
	overlay.X = clamp01(cx - width/2)
	overlay.Y = clamp01(cy - height/2)
	if overlay.X+overlay.W > 1 {
		overlay.X = 1 - overlay.W
	}
	if overlay.Y+overlay.H > 1 {
		overlay.Y = 1 - overlay.H
	}
}

func (a *app) beginSaveEdit() {
	if a.busy || a.edit == nil || len(a.edit.overlays) == 0 || a.win == nil {
		return
	}
	state := a.edit
	edits := make([]Overlay, 0, len(state.overlays))
	for _, current := range state.overlays {
		edit := Overlay{
			Page:      current.Page,
			Kind:      current.Kind,
			Text:      current.Text,
			FontSize:  current.FontSize,
			X:         current.X,
			Y:         current.Y,
			W:         current.W,
			H:         current.H,
			ImagePath: current.ImagePath,
		}
		edits = append(edits, edit)
	}
	stem := strings.TrimSuffix(state.name, filepath.Ext(state.name))
	defaultPath := filepath.Join(filepath.Dir(state.path), stem+"-edited.pdf")
	job := a.startJob("Choose where to save")
	if job == nil {
		return
	}
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      a.win,
			Title:       "Save edited PDF",
			DefaultPath: defaultPath,
			Filters:     []mygo.FileFilter{pdfFilter},
			ButtonLabel: "Save",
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
		result, err := ApplyEdits(state.path, path, edits, progress)
		if err != nil {
			a.finishJob(job, func() {
				a.feedback = &feedback{Kind: feedbackError, Title: "Couldn't save the edited PDF", Detail: friendlyEditError(err)}
			})
			return
		}
		a.finishJob(job, func() {
			a.feedback = &feedback{
				Kind:   feedbackSuccess,
				Title:  "Saved edited PDF",
				Detail: fmt.Sprintf("%s · %s · %s", plural(result.Pages, "page", "pages"), filepath.Base(path), formatBytes(result.Bytes)),
				Reveal: path,
			}
		})
	}()
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func (a *app) currentEditOverlays() []*editOverlay {
	if a.edit == nil {
		return nil
	}
	var out []*editOverlay
	for _, overlay := range a.edit.overlays {
		if overlay.Page == a.edit.page {
			out = append(out, overlay)
		}
	}
	return out
}

func friendlyEditError(err error) string {
	switch {
	case errors.Is(err, errNoPDFRenderer):
		return "Editing needs a PDF page renderer. Install Poppler (pdftoppm) or LibreOffice, then reopen the PDF."
	case errors.Is(err, ErrEncrypted):
		return "This PDF is password-protected. Remove its password and try again."
	case errors.Is(err, ErrUnsupported):
		return "This PDF uses a feature the editor can't write. Try exporting it as a standard PDF."
	case errors.Is(err, ErrCorrupt):
		return "This PDF is damaged or isn't a valid PDF."
	case errors.Is(err, errNoOfficeConverter):
		return "LibreOffice is needed to render PDF pages when Poppler isn't installed. Install LibreOffice, or set PEDEEF_SOFFICE."
	case errors.Is(err, os.ErrPermission):
		return "The file or folder can't be written because of file permissions."
	case errors.Is(err, os.ErrNotExist):
		return "A source file or destination folder no longer exists."
	default:
		return err.Error()
	}
}
