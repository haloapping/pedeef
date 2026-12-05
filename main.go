package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func main() {
	configureRenderer()
	mygo.App.SetName("Pedeef")

	a := &app{}
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		if a.preview != nil {
			a.preview.discard()
			a.preview = nil
		}
	})
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "Pedeef — PDF Merge, Split & Edit",
			Width:     980,
			Height:    700,
			MinWidth:  760,
			MinHeight: 560,
			StateKey:  "main",
			Content:   ui.View(a.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
