package main

import "github.com/egoist/mygo/ui"

func lineIcon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`))
}

var (
	iconMerge        = lineIcon(`<path d="m12 2 9 5-9 5-9-5 9-5Z"/><path d="m3 12 9 5 9-5"/><path d="m3 17 9 5 9-5"/>`)
	iconSplit        = lineIcon(`<circle cx="6" cy="6" r="2.6"/><circle cx="6" cy="18" r="2.6"/><path d="M20 4 8.8 15.2"/><path d="m14.8 14.8 5.2 5.2"/><path d="M8.8 8.8 11.5 11.5"/>`)
	iconFile         = lineIcon(`<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/><path d="M9 13h6M9 17h4"/>`)
	iconFilePlus     = lineIcon(`<path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z"/><path d="M14 3v5h5"/><path d="M12 12v6M9 15h6"/>`)
	iconPlus         = lineIcon(`<path d="M12 5v14M5 12h14"/>`)
	iconX            = lineIcon(`<path d="m6 6 12 12M18 6 6 18"/>`)
	iconChevronUp    = lineIcon(`<path d="m6 15 6-6 6 6"/>`)
	iconChevronDown  = lineIcon(`<path d="m6 9 6 6 6-6"/>`)
	iconTrash        = lineIcon(`<path d="M4 7h16"/><path d="M9 7V5a2 2 0 0 1 2-2h2a2 2 0 0 1 2 2v2"/><path d="M6 7l1 12a2 2 0 0 0 2 2h6a2 2 0 0 0 2-2l1-12"/><path d="M10 11v6M14 11v6"/>`)
	iconGrip         = lineIcon(`<path d="M9 5h.01M9 12h.01M9 19h.01M15 5h.01M15 12h.01M15 19h.01"/>`)
	iconCheck        = lineIcon(`<path d="M20 6 9 17l-5-5"/>`)
	iconAlert        = lineIcon(`<circle cx="12" cy="12" r="9"/><path d="M12 8v5"/><path d="M12 16h.01"/>`)
	iconLock         = lineIcon(`<rect x="4" y="10" width="16" height="11" rx="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3"/>`)
	iconFolder       = lineIcon(`<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>`)
	iconReplace      = lineIcon(`<path d="M20 11A8 8 0 0 0 6.3 5.3L4 7.5"/><path d="M4 3v4.5h4.5"/><path d="M4 13a8 8 0 0 0 13.7 5.7L20 16.5"/><path d="M20 21v-4.5h-4.5"/>`)
	iconArrowRight   = lineIcon(`<path d="M5 12h14"/><path d="m13 6 6 6-6 6"/>`)
	iconChevronLeft  = lineIcon(`<path d="m15 6-6 6 6 6"/>`)
	iconChevronRight = lineIcon(`<path d="m9 6 6 6-6 6"/>`)
	iconEdit         = lineIcon(`<path d="M12 20h9"/><path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z"/>`)
	iconImage        = lineIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><circle cx="8.5" cy="9.5" r="1.5"/><path d="m21 15-5-5L5 20"/>`)
	iconSignature    = lineIcon(`<path d="M3 17c3.5 0 4-8 7-8 2.3 0 1.7 5 4 5 1.6 0 1.8-3 3-3 1 0 1.3 1.6 4 1.6"/><path d="M3 21h18"/>`)
)
