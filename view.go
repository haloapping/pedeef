package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

type mergeRowAction uint8

const (
	mergeActionUp mergeRowAction = iota
	mergeActionDown
	mergeActionRemove
)

// mergeRowKey avoids formatting a fresh key string for every row on every
// frame; the struct compares by value and stays on the stack.
type mergeRowKey struct {
	id     int
	action mergeRowAction
}

func (a *app) view(c *ui.Context) {
	t := c.Theme()
	width, _ := c.Size()
	pad := float32(30)
	if width < 860 {
		pad = 22
	}
	c.OnShortcut(ui.Cmd, ui.KeyO, func() {
		if a.busy || a.preview != nil {
			return
		}
		if a.mode == modeEdit {
			a.openEditPDF()
			return
		}
		a.openFiles(a.mode)
	})

	ui.Column(c).Fill().Background(t.Background).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).WidthPercent(100).MaxWidth(960).Padding(16, pad, 18).Gap(12).Children(func() {
			a.header(c, t)
			ui.Divider(c)
			a.main(c, t, width)
			a.footer(c, t)
			a.attributionFooter(c, t)
		})
	})
}

func (a *app) attributionFooter(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Role(ui.RoleContentInfo).FillWidth().Height(16).Justify(ui.Center).
		AlignItems(ui.Center).Gap(4).Label("Made with ❤️ by haloapping + Anak Intern").
		Children(func() {
			ui.Text(c, "Made with ❤️ by").FontSize(10.5).TextColor(t.TextMuted).SingleLine()
			ui.Link(c, "haloapping", "https://haloapping.onrender.com").
				FontSize(10.5).Underline().DecorationThickness(1).UnderlineOffset(2)
			ui.Text(c, "+ Anak Intern").FontSize(10.5).TextColor(t.TextMuted).SingleLine()
		})
}

func (a *app) header(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Role(ui.RoleBanner).Height(38).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(34, 34).Radius(9).Background(t.Text).Center().Children(func() {
			ui.Icon(c, iconMerge).Size(18, 18).TextColor(t.Background)
		})
		ui.Column(c).Gap(0).Justify(ui.Center).Children(func() {
			ui.Text(c, "Pedeef").FontSize(15).Bold().SingleLine()
			ui.Text(c, "Merge, split & edit PDFs").FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
		ui.Spacer(c)
		mode := ui.Segmented(c, &a.mode, "Merge", "Split", "Edit").
			FillEqually().Width(285).Label("Mode").Disabled(a.busy || a.preview != nil)
		if mode.Changed() {
			a.feedback = nil
		}
	})
}

func (a *app) main(c *ui.Context, t *ui.Theme, width float32) {
	ui.Column(c).Role(ui.RoleMain).Grow(1).Gap(12).Children(func() {
		a.heading(c, t, width)
		a.feedbackBanner(c, t)
		if a.preview != nil {
			a.previewBody(c, t)
			return
		}
		switch a.mode {
		case modeMerge:
			a.mergeBody(c, t)
		case modeSplit:
			a.splitBody(c, t)
		case modeEdit:
			a.editBody(c, t)
		}
	})
}

func (a *app) heading(c *ui.Context, t *ui.Theme, width float32) {
	title, subtitle := "Merge files", "Combine PDFs, documents, and images into one PDF."
	if a.preview != nil {
		title, subtitle = "Merge preview", "Review page ranges, drag files to reorder, then save or open the PDF."
	} else if a.mode == modeSplit {
		title, subtitle = "Split a PDF", "Save every page, or custom page ranges, in a single ZIP archive."
	} else if a.mode == modeEdit {
		title, subtitle = "Edit a PDF", "Add text, images, and signatures without changing the original page layout."
	}
	ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, title).Role(ui.RoleHeading).FontSize(25).Bold().SingleLine()
			ui.Text(c, subtitle).FontSize(12.5).TextColor(t.TextMuted).SingleLine()
		})
		if width >= 830 {
			ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconLock).Size(11, 11).TextColor(t.TextMuted)
				ui.Text(c, "On-device").FontSize(11).TextColor(t.TextMuted)
			})
		}
	})
}

func (a *app) feedbackBanner(c *ui.Context, t *ui.Theme) {
	if a.feedback == nil {
		return
	}
	success := a.feedback.Kind == feedbackSuccess
	if success && a.announcedFeedback != a.feedback {
		c.Announce(a.feedback.Title)
		a.announcedFeedback = a.feedback
	}
	accent := t.Danger
	role := ui.RoleAlert
	icon := iconAlert
	if success {
		accent = t.Success
		role = ui.RoleStatus
		icon = iconCheck
	}
	row := ui.Row(c).Role(role).Padding(11, 13).Gap(10).Radius(9).
		Background(t.Surface).Border(1, accent.Alpha(0.5)).AlignItems(ui.Start)
	row.Children(func() {
		ui.Icon(c, icon).Size(16, 16).TextColor(accent).MarginTop(1)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, a.feedback.Title).FontSize(13).Bold()
			if a.feedback.Detail != "" {
				ui.Text(c, a.feedback.Detail).FontSize(12).TextColor(t.TextMuted).Selectable()
			}
		})
		if a.feedback.Reveal != "" {
			ui.Button(c, "Show in folder").OnClick(a.revealFeedbackFile)
		}
		a.iconButton(c, "dismiss-feedback", "Dismiss", "Dismiss", iconX, false, false, a.dismissFeedback)
	})
}

func (a *app) mergeBody(c *ui.Context, t *ui.Theme) {
	if len(a.mergeFiles) == 0 {
		a.emptyState(c, t, modeMerge)
		return
	}
	drop := ui.Column(c).Grow(1)
	over := drop.FileDragOver()
	drop.Children(func() {
		ui.Column(c).Grow(1).Gap(9).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				hint := "Drag rows to reorder"
				hintColor := t.TextMuted
				hintIcon := iconGrip
				if len(a.mergeFiles) == 1 {
					hint = "Add one more file to merge"
					hintIcon = iconPlus
				}
				if over {
					hint = "Drop to add files"
					hintColor = t.Accent
				}
				ui.Icon(c, hintIcon).Size(12, 12).TextColor(hintColor)
				ui.Text(c, hint).FontSize(11.5).TextColor(hintColor).SingleLine()
				ui.Spacer(c)
				a.addFilesButton(c, modeMerge)
				ui.Button(c, "Clear").OnClick(a.clearMerge).Disabled(a.busy)
			})
			a.mergeListCard(c, t, over)
		})
		if files := drop.DroppedFiles(); len(files) > 0 {
			a.acceptDropped(files, modeMerge)
		}
	})
}

func (a *app) mergeListCard(c *ui.Context, t *ui.Theme, over bool) {
	card := ui.Column(c).Grow(1).Clip().Radius(11).Background(t.Surface).Border(1, t.Border)
	if over {
		card.Border(2, t.Accent)
	}
	card.Children(func() {
		a.mergeList.Key = func(i int) any { return a.mergeFiles[i].ID }
		a.mergeList.Label = func(i int) string { return a.mergeFiles[i].Name }
		a.mergeList.Reorder = nil
		if !a.busy {
			a.mergeList.Reorder = a.reorderMerge
		}
		ui.List(c, &a.mergeList, len(a.mergeFiles), func(i int) {
			a.mergeRow(c, t, i)
		}).Grow(1).Padding(5)
	})
}

func (a *app) mergeRow(c *ui.Context, t *ui.Theme, i int) {
	file := a.mergeFiles[i]
	row := ui.Row(c).Padding(6, 8).Gap(9).Radius(7).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(t.SurfaceHover)
	}
	row.Children(func() {
		ui.Icon(c, iconGrip).Size(13, 13).TextColor(t.TextMuted).Opacity(0.55)
		ui.Box(c).Size(22, 22).Radius(6).Background(t.Background).Center().Children(func() {
			ui.Textf(c, "%d", i+1).FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
		ui.Box(c).Size(34, 34).Radius(8).Background(t.Accent.Alpha(0.10)).Center().Children(func() {
			ui.Icon(c, iconFile).Size(17, 17).TextColor(t.Accent)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, file.Name).FontSize(13).SingleLine().Tooltip(file.Name)
			ui.Text(c, file.meta()).FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
		a.iconButton(c, mergeRowKey{file.ID, mergeActionUp}, "Move up", "Move up", iconChevronUp,
			a.busy || i == 0, false, func() { a.moveMerge(i, -1) })
		a.iconButton(c, mergeRowKey{file.ID, mergeActionDown}, "Move down", "Move down", iconChevronDown,
			a.busy || i == len(a.mergeFiles)-1, false, func() { a.moveMerge(i, 1) })
		a.iconButton(c, mergeRowKey{file.ID, mergeActionRemove}, "Remove", "Remove from merge", iconX,
			a.busy, true, func() { a.removeMerge(i) })
	})
}

func (a *app) addFilesButton(c *ui.Context, mode int) {
	label := "Add files"
	if mode == modeSplit {
		label = "Choose another PDF"
	}
	button := ui.Button(c, "").Label(label).KeyShortcuts(ui.Cmd, ui.KeyO).
		Disabled(a.busy).OnClick(func() { a.openFiles(mode) })
	button.Children(func() {
		ui.Icon(c, iconPlus).Size(13, 13)
		ui.Text(c, label).SingleLine()
	})
}

func (a *app) emptyState(c *ui.Context, t *ui.Theme, mode int) {
	title := "Drop files here"
	subtitle := "PDFs, Word, Excel, images, and more. Choose files or drag them in."
	buttonLabel := "Choose files"
	if mode == modeSplit {
		title = "Drop a PDF here"
		subtitle = "Choose one file; its pages will be saved in a ZIP archive."
		buttonLabel = "Choose PDF"
	}
	zone := ui.Column(c).Grow(1).MinHeight(235).Radius(14).
		Border(1.2, t.Border).BorderStyle(ui.BorderDashed).
		Background(t.Surface).Center().Padding(24).Gap(11)
	if zone.FileDragOver() {
		zone.Border(2, t.Accent).Background(t.Surface.Mix(t.Accent, 0.08))
	}
	zone.Children(func() {
		ui.Box(c).Size(62, 62).Radius(17).Background(t.Accent.Alpha(0.11)).Center().Children(func() {
			icon := iconMerge
			if mode == modeSplit {
				icon = iconSplit
			}
			ui.Icon(c, icon).Size(29, 29).TextColor(t.Accent)
		})
		ui.Text(c, title).FontSize(19).Bold().SingleLine()
		ui.Text(c, subtitle).FontSize(12).TextColor(t.TextMuted).TextAlign(ui.Center)
		button := ui.PrimaryButton(c, "").Label(buttonLabel).KeyShortcuts(ui.Cmd, ui.KeyO).
			Disabled(a.busy).OnClick(func() { a.openFiles(mode) })
		button.Children(func() {
			ui.Icon(c, iconPlus).Size(13, 13)
			ui.Text(c, buttonLabel).SingleLine()
		})
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconLock).Size(10.5, 10.5).TextColor(t.TextMuted)
			ui.Text(c, "Files are processed on your device. Nothing is uploaded.").
				FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
		if mode == modeMerge {
			ui.Text(c, "Word, Excel, presentation, and image files convert with LibreOffice.").
				FontSize(10.5).TextColor(t.TextMuted).SingleLine()
		}
	})
	if files := zone.DroppedFiles(); len(files) > 0 {
		a.acceptDropped(files, mode)
	}
}

func (a *app) splitBody(c *ui.Context, t *ui.Theme) {
	if a.splitFile == nil {
		a.emptyState(c, t, modeSplit)
		return
	}
	drop := ui.Column(c).Grow(1)
	over := drop.FileDragOver()
	drop.Children(func() {
		ui.Scroll(c).Grow(1).Padding(0, 0, 2, 0).Children(func() {
			ui.Column(c).Gap(11).Children(func() {
				a.splitFileCard(c, t, over)
				a.splitOptionsCard(c, t)
				ui.Text(c, "You'll choose where to save the ZIP. WinRAR, Finder, and Explorer can open it.").
					FontSize(11).TextColor(t.TextMuted).PaddingLeft(3)
			})
		})
		if files := drop.DroppedFiles(); len(files) > 0 {
			a.acceptDropped(files, modeSplit)
		}
	})
}

func (a *app) splitFileCard(c *ui.Context, t *ui.Theme, over bool) {
	card := ui.Row(c).Padding(13, 14).Gap(11).Radius(11).Background(t.Surface).
		Border(1, t.Border).AlignItems(ui.Center)
	if over {
		card.Border(2, t.Accent)
	}
	card.Children(func() {
		ui.Box(c).Size(42, 42).Radius(10).Background(t.Accent.Alpha(0.10)).Center().Children(func() {
			ui.Icon(c, iconFile).Size(21, 21).TextColor(t.Accent)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, a.splitFile.Name).FontSize(14).SingleLine().Tooltip(a.splitFile.Name)
			ui.Text(c, a.splitFile.meta()).FontSize(11.5).TextColor(t.TextMuted).SingleLine()
		})
		a.addFilesButton(c, modeSplit)
		a.iconButton(c, "clear-split", "Remove PDF", "Remove PDF", iconX, a.busy, true, a.clearSplit)
	})
}

func (a *app) splitOptionsCard(c *ui.Context, t *ui.Theme) {
	card := ui.Column(c).Padding(16).Gap(11).Radius(11).Background(t.Surface).Border(1, t.Border)
	card.Children(func() {
		ui.Text(c, "Split into").FontSize(11.5).Bold().TextColor(t.TextMuted)
		ui.Segmented(c, &a.splitMode, "Every page", "Custom ranges").
			FillEqually().Width(300).Label("Split options").Disabled(a.busy)

		switch a.splitMode {
		case splitEveryPage:
			if a.splitFile.Pages == 1 {
				ui.Text(c, "Creates 1 PDF in a ZIP archive.").FontSize(12).TextColor(t.TextMuted)
			} else {
				ui.Textf(c, "Creates %s in one ZIP archive, one file for each page.",
					plural(a.splitFile.Pages, "PDF", "PDFs")).
					FontSize(12).TextColor(t.TextMuted)
			}
		case splitCustomRanges:
			ui.Text(c, "Use commas to separate ranges: 1-3, 5, 8-10. Each range becomes a PDF in the archive.").
				FontSize(12).TextColor(t.TextMuted)
			ui.TextInput(c, &a.rangeInput).Label("Page ranges").Placeholder("1-3, 5, 8-10").
				FillWidth().Disabled(a.busy)
			ranges, err := a.splitRanges()
			switch {
			case strings.TrimSpace(a.rangeInput) == "":
				ui.Text(c, "Enter at least one page or range.").FontSize(11.5).TextColor(t.TextMuted)
			case err != nil:
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconAlert).Size(12, 12).TextColor(t.Danger)
					ui.Text(c, err.Error()).FontSize(11.5).TextColor(t.Danger)
				})
			default:
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, iconCheck).Size(12, 12).TextColor(t.Success)
					ui.Text(c, rangesSummary(ranges)).FontSize(11.5).TextColor(t.TextMuted)
				})
			}
		}
	})
}

func (a *app) previewBody(c *ui.Context, t *ui.Theme) {
	prepared := a.preview
	ui.Column(c).Grow(1).Gap(11).Children(func() {
		ui.Row(c).Padding(13, 14).Gap(11).Radius(11).Background(t.Surface).
			Border(1, t.Border).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(42, 42).Radius(10).Background(t.Accent.Alpha(0.10)).Center().Children(func() {
				ui.Icon(c, iconMerge).Size(21, 21).TextColor(t.Accent)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Textf(c, "One PDF · %s", plural(prepared.pages, "page", "pages")).
					FontSize(14).Bold().SingleLine()
				ui.Textf(c, "%s · %s", plural(len(prepared.entries), "file", "files"),
					formatBytes(prepared.sourceBytes())).FontSize(11.5).TextColor(t.TextMuted).SingleLine()
			})
			ui.Button(c, "Open PDF preview").Disabled(a.busy).OnClick(a.openMergedPreview)
		})
		card := ui.Column(c).Grow(1).Clip().Radius(11).Background(t.Surface).
			Border(1, t.Border)
		card.Children(func() {
			a.previewList.Key = func(i int) any { return prepared.entries[i].File.ID }
			a.previewList.Label = func(i int) string { return prepared.entries[i].File.Name }
			a.previewList.Reorder = nil
			if !a.busy {
				a.previewList.Reorder = a.reorderPreview
			}
			ui.List(c, &a.previewList, len(prepared.entries), func(i int) {
				a.previewRow(c, t, i, prepared.entries[i])
			}).Grow(1).Padding(6)
		})
	})
}

func (a *app) previewRow(c *ui.Context, t *ui.Theme, i int, entry previewEntry) {
	row := ui.Row(c).Padding(7, 9).Gap(9).Radius(7).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(t.SurfaceHover)
	}
	row.Children(func() {
		ui.Icon(c, iconGrip).Size(13, 13).TextColor(t.TextMuted).Opacity(0.55)
		ui.Box(c).Size(22, 22).Radius(6).Background(t.Background).Center().Children(func() {
			ui.Textf(c, "%d", i+1).FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
		ui.Box(c).Size(34, 34).Radius(8).Background(t.Accent.Alpha(0.10)).Center().Children(func() {
			ui.Icon(c, iconFile).Size(17, 17).TextColor(t.Accent)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, entry.File.Name).FontSize(13).SingleLine().Tooltip(entry.File.Name)
			ui.Textf(c, "%s · %s", entry.File.Kind.label(), formatBytes(entry.File.Size)).
				FontSize(11).TextColor(t.TextMuted).SingleLine()
		})
		ui.Box(c).Padding(4, 8).Radius(6).Background(t.Accent.Alpha(0.10)).Center().Children(func() {
			ui.Text(c, entry.pageRange()).FontSize(11).TextColor(t.Accent).SingleLine()
		})
	})
}

func (a *app) previewFooter(c *ui.Context, t *ui.Theme) {
	prepared := a.preview
	ui.Column(c).Role(ui.RoleContentInfo).Gap(9).Children(func() {
		ui.Divider(c)
		ui.Row(c).Height(36).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Textf(c, "%s · %s", plural(prepared.pages, "page", "pages"),
				plural(len(prepared.entries), "file", "files")).
				FontSize(12).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
			ui.Button(c, "Back").OnClick(a.closePreview)
			ui.PrimaryButton(c, "Merge & Save").OnClick(a.beginSaveMerge)
		})
	})
}

func (a *app) footer(c *ui.Context, t *ui.Theme) {
	if a.busy {
		a.busyFooter(c, t)
		return
	}
	if a.preview != nil {
		a.previewFooter(c, t)
		return
	}
	switch a.mode {
	case modeMerge:
		if len(a.mergeFiles) == 0 {
			return
		}
		a.actionFooter(c, t, a.mergeSummary(), a.mergeButtonLabel(), len(a.mergeFiles) >= 2, a.beginPreview)
	case modeSplit:
		if a.splitFile == nil {
			return
		}
		ranges, err := a.splitRanges()
		summary := "Fix the page ranges to continue."
		if err == nil {
			summary = rangesSummary(ranges)
		}
		a.actionFooter(c, t, summary, "Split to ZIP", err == nil, a.beginSplit)
	case modeEdit:
		a.editFooter(c, t)
	}
}

func (a *app) actionFooter(c *ui.Context, t *ui.Theme, summary, label string, enabled bool, action func()) {
	ui.Column(c).Role(ui.RoleContentInfo).Gap(9).Children(func() {
		ui.Divider(c)
		ui.Row(c).Height(36).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Text(c, summary).FontSize(12).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
			ui.PrimaryButton(c, label).Disabled(!enabled).OnClick(action)
		})
	})
}

func (a *app) busyFooter(c *ui.Context, t *ui.Theme) {
	stage, done, total := "Working", 0, 0
	if a.job != nil {
		stage, done, total = a.job.snapshot()
	}
	value := float64(-1)
	if total > 0 {
		value = float64(done) / float64(total)
		if value > 1 {
			value = 1
		}
	}
	ui.Column(c).Role(ui.RoleContentInfo).Gap(9).Children(func() {
		ui.Divider(c)
		ui.Row(c).Height(36).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c).FontSize(15).TextColor(t.Accent).Label("Working")
			ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
				ui.Text(c, stage).FontSize(12).SingleLine()
				ui.Progress(c, value).Height(3).Label(stage)
			})
			if total > 0 {
				ui.Textf(c, "%d%%", int(value*100)).FontSize(11).TextColor(t.TextMuted).SingleLine()
			}
		})
	})
}

func (f sourceFile) meta() string {
	if f.Kind == kindPDF {
		return fmt.Sprintf("PDF · %s · %s", plural(f.Pages, "page", "pages"), formatBytes(f.Size))
	}
	return fmt.Sprintf("%s · %s", f.Kind.label(), formatBytes(f.Size))
}

func (a *app) mergeSummary() string {
	return fmt.Sprintf("%s · %s",
		plural(len(a.mergeFiles), "file", "files"),
		formatBytes(a.totalMergeBytes()))
}

func (a *app) mergeButtonLabel() string {
	return "Preview & merge"
}

func (a *app) iconButton(c *ui.Context, key any, label, tooltip string, icon *ui.SVG, disabled, danger bool, action func()) ui.Element {
	t := c.Theme()
	c.Key(key)
	button := ui.ButtonBase(c).Label(label).Tooltip(tooltip).Size(27, 27).Radius(6).
		Center().TextColor(t.TextMuted).Disabled(disabled).OnClick(action)
	if button.Hovered() && !disabled {
		button.Background(t.SurfacePressed)
		button.TextColor(t.Text)
		if danger {
			button.TextColor(t.Danger)
		}
	}
	button.Children(func() {
		ui.Icon(c, icon).Size(14, 14)
	})
	return button
}
