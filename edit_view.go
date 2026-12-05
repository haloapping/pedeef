package main

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo/ui"
)

type editOverlayKey struct {
	id int
}

func (a *app) editEmptyState(c *ui.Context, t *ui.Theme) {
	zone := ui.Column(c).Grow(1).MinHeight(235).Radius(14).
		Border(1.2, t.Border).BorderStyle(ui.BorderDashed).
		Background(t.Surface).Center().Padding(24).Gap(11)
	zone.Children(func() {
		ui.Box(c).Size(62, 62).Radius(17).Background(t.Accent.Alpha(0.11)).Center().Children(func() {
			ui.Icon(c, iconEdit).Size(29, 29).TextColor(t.Accent)
		})
		ui.Text(c, "Choose a PDF to edit").FontSize(19).Bold().SingleLine()
		ui.Text(c, "Add text, images, and signatures as overlays. The existing page layout stays unchanged.").
			FontSize(12).TextColor(t.TextMuted).TextAlign(ui.Center)
		button := ui.PrimaryButton(c, "").Label("Choose PDF").KeyShortcuts(ui.Cmd, ui.KeyO).
			Disabled(a.busy).OnClick(a.openEditPDF)
		button.Children(func() {
			ui.Icon(c, iconPlus).Size(13, 13)
			ui.Text(c, "Choose PDF").SingleLine()
		})
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconLock).Size(10.5, 10.5).TextColor(t.TextMuted)
			ui.Text(c, "Edits are saved to a new PDF. Nothing is uploaded.").
				FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
	})
}

func (a *app) editBody(c *ui.Context, t *ui.Theme) {
	if a.edit == nil {
		a.editEmptyState(c, t)
		return
	}
	state := a.edit
	if len(state.pages) == 0 || state.page < 0 || state.page >= len(state.pages) {
		a.editEmptyState(c, t)
		return
	}
	width, height := c.Size()
	maxPageW := float32(width) - 320
	if maxPageW > 640 {
		maxPageW = 640
	}
	if maxPageW < 180 {
		maxPageW = 180
	}
	maxPageH := float32(height) - 280
	if a.feedback != nil {
		maxPageH -= 60
	}
	if maxPageH > 560 {
		maxPageH = 560
	}
	if maxPageH < 220 {
		maxPageH = 220
	}
	ui.Column(c).Grow(1).Gap(10).Children(func() {
		a.editToolbar(c, t)
		ui.Row(c).Grow(1).Gap(12).AlignItems(ui.Start).Children(func() {
			a.editCanvas(c, t, maxPageW, maxPageH)
			a.editProperties(c, t)
		})
	})
}

func (a *app) editToolbar(c *ui.Context, t *ui.Theme) {
	state := a.edit
	ui.Row(c).Gap(8).Height(36).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(28, 28).Radius(7).Background(t.Accent.Alpha(0.10)).Center().Children(func() {
			ui.Icon(c, iconEdit).Size(14, 14).TextColor(t.Accent)
		})
		ui.Text(c, state.name).FontSize(12.5).SingleLine().Tooltip(state.path).Grow(1).MinWidth(0)
		ui.Button(c, "Open").Disabled(a.busy).OnClick(a.openEditPDF)
		a.iconButton(c, "edit-prev", "Previous page", "Previous page", iconChevronLeft,
			a.busy || state.page == 0, false, func() { a.changeEditPage(-1) })
		ui.Textf(c, "Page %d / %d", state.page+1, len(state.pages)).
			FontSize(12).TextColor(t.TextMuted).SingleLine()
		a.iconButton(c, "edit-next", "Next page", "Next page", iconChevronRight,
			a.busy || state.page+1 >= len(state.pages), false, func() { a.changeEditPage(1) })
	})
}

func (a *app) editCanvas(c *ui.Context, t *ui.Theme, maxW, maxH float32) {
	state := a.edit
	g := state.pages[state.page]
	scale := min(float64(maxW)/g.DisplayW, float64(maxH)/g.DisplayH)
	if scale <= 0 {
		scale = 0.1
	}
	pageW := float32(g.DisplayW * scale)
	pageH := float32(g.DisplayH * scale)
	ui.Box(c).Grow(1).Center().Children(func() {
		page := ui.Box(c).Size(pageW, pageH).Clip().Background(ui.Hex("#ffffff")).
			Border(1, t.Border).Radius(2)
		page.Children(func() {
			if state.bitmap != nil {
				ui.Image(c, state.bitmap).Label("PDF page preview").Size(pageW, pageH).Fit(ui.FillBox)
			}
			for _, overlay := range state.overlays {
				if overlay.Page != state.page {
					continue
				}
				a.editOverlayElement(c, t, overlay, pageW, pageH)
			}
		})
	})
}

func (a *app) editOverlayElement(c *ui.Context, t *ui.Theme, overlay *editOverlay, pageW, pageH float32) {
	selected := a.edit.selected == overlay
	x := float32(overlay.X) * pageW
	y := float32(overlay.Y) * pageH
	if overlay.Kind == imageOverlay {
		w := float32(overlay.W) * pageW
		h := float32(overlay.H) * pageH
		box := ui.Box(c).Key(editOverlayKey{overlay.ID}).Absolute().Left(x).Top(y).Size(w, h).
			Label("Image or signature overlay").
			Cursor(ui.CursorMove).Disabled(a.busy).Clip().Radius(2).
			OnClick(func() {
				if !a.busy {
					a.edit.selected = overlay
					a.feedback = nil
				}
			})
		if selected {
			box.Border(1.5, t.Accent)
		}
		box.Children(func() {
			if overlay.Image != nil {
				ui.Image(c, overlay.Image).Size(w, h).Fit(ui.FillBox)
			} else {
				ui.Box(c).Fill().Background(t.Accent.Alpha(0.10))
			}
		})
		if dx, dy, ok := box.Dragged(); ok && !a.busy {
			overlay.X = clamp01(overlay.X + float64(dx)/float64(pageW))
			overlay.Y = clamp01(overlay.Y + float64(dy)/float64(pageH))
			if overlay.X+overlay.W > 1 {
				overlay.X = max(0, 1-overlay.W)
			}
			if overlay.Y+overlay.H > 1 {
				overlay.Y = max(0, 1-overlay.H)
			}
			a.edit.selected = overlay
		}
		return
	}
	fontPx := float32(overlay.FontSize * float64(pageH) / a.edit.pages[a.edit.page].DisplayH)
	if fontPx < 4 {
		fontPx = 4
	}
	text := overlay.Text
	if text == "" {
		text = " "
	}
	box := ui.Box(c).Key(editOverlayKey{overlay.ID}).Absolute().Left(x).Top(y).
		Padding(3, 4).Radius(3).Cursor(ui.CursorMove).Disabled(a.busy).
		OnClick(func() {
			if !a.busy {
				a.edit.selected = overlay
				a.feedback = nil
			}
		})
	if selected {
		box.Background(t.Accent.Alpha(0.12)).Border(1.5, t.Accent)
	}
	box.Children(func() {
		ui.Text(c, text).FontSize(fontPx).TextColor(ui.Hex("#111827")).SingleLine()
	})
	if dx, dy, ok := box.Dragged(); ok && !a.busy {
		overlay.X = clamp01(overlay.X + float64(dx)/float64(pageW))
		overlay.Y = clamp01(overlay.Y + float64(dy)/float64(pageH))
		a.edit.selected = overlay
	}
}

func (a *app) editProperties(c *ui.Context, t *ui.Theme) {
	state := a.edit
	ui.Scroll(c).Width(245).Grow(1).Padding(0, 0, 4, 0).Children(func() {
		ui.Column(c).Gap(10).Children(func() {
			add := ui.Column(c).Padding(13).Gap(8).Radius(11).Background(t.Surface).Border(1, t.Border)
			add.Children(func() {
				ui.Text(c, "Add to this page").FontSize(11.5).Bold().TextColor(t.TextMuted)
				ui.Button(c, "Add text").FillWidth().Disabled(a.busy).OnClick(a.addEditText)
				ui.Button(c, "Add image / signature").FillWidth().Disabled(a.busy).OnClick(a.addEditImage)
			})

			selected := state.selected
			if selected == nil || selected.Page != state.page {
				card := ui.Column(c).Padding(13).Gap(5).Radius(11).Background(t.Surface).Border(1, t.Border)
				card.Children(func() {
					ui.Text(c, "No selection").FontSize(12.5).Bold()
					ui.Text(c, "Click an overlay to edit it, or drag it on the page to move it.").
						FontSize(11.5).TextColor(t.TextMuted)
				})
				return
			}

			card := ui.Column(c).Padding(13).Gap(9).Radius(11).Background(t.Surface).Border(1, t.Border)
			card.Children(func() {
				if selected.Kind == textOverlay {
					ui.Text(c, "Text overlay").FontSize(12).Bold()
					ui.Text(c, "Text").FontSize(10.5).TextColor(t.TextMuted)
					ui.TextInput(c, &selected.Text).Label("Text").Disabled(a.busy)
					ui.Text(c, "Font size").FontSize(10.5).TextColor(t.TextMuted)
					ui.NumberInput(c, &selected.FontSize, 6, 96, 1).Label("Font size").Disabled(a.busy)
					ui.Text(c, "The original text and layout underneath are not changed.").
						FontSize(10.5).TextColor(t.TextMuted)
				} else {
					ui.Text(c, "Image / signature").FontSize(12).Bold()
					name := filepath.Base(selected.ImagePath)
					ui.Text(c, name).FontSize(11.5).TextColor(t.TextMuted).SingleLine().Tooltip(selected.ImagePath)
					ui.Textf(c, "Width: %d%% of the page", int(selected.W*100)).
						FontSize(11).TextColor(t.TextMuted)
					ui.Row(c).Gap(6).Children(func() {
						ui.Button(c, "Smaller").Disabled(a.busy).OnClick(func() { a.resizeEditImage(false) })
						ui.Button(c, "Larger").Disabled(a.busy).OnClick(func() { a.resizeEditImage(true) })
					})
				}
				ui.Button(c, "Remove overlay").TextColor(t.Danger).Disabled(a.busy).OnClick(a.deleteEditOverlay)
			})

			ui.Column(c).Padding(12).Gap(3).Radius(10).Background(t.Background).Children(func() {
				ui.Text(c, "Layout is preserved").FontSize(11).Bold().TextColor(t.TextMuted)
				ui.Text(c, "Every edit is a separate transparent layer. Existing page content is copied as-is.").
					FontSize(10.5).TextColor(t.TextMuted)
			})
		})
	})
}

func (a *app) editFooter(c *ui.Context, t *ui.Theme) {
	state := a.edit
	if state == nil {
		return
	}
	onPage := 0
	for _, overlay := range state.overlays {
		if overlay.Page == state.page {
			onPage++
		}
	}
	summary := fmt.Sprintf("%s on this page · %s total",
		plural(onPage, "overlay", "overlays"), plural(len(state.overlays), "overlay", "overlays"))
	a.actionFooter(c, t, summary, "Save edited PDF", len(state.overlays) > 0 && !a.busy, a.beginSaveEdit)
}
