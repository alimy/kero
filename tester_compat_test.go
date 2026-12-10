package main

import "github.com/egoist/mygo/ui"

func testerPoint(x, y float32) ui.Point { return ui.Point{X: x, Y: y} }

func clickAt(tt *ui.Tester, x, y float32) { tt.ClickAt(testerPoint(x, y)) }

func moveTo(tt *ui.Tester, x, y float32) { tt.MoveTo(testerPoint(x, y)) }

func press(tt *ui.Tester, x, y float32) { tt.PressButton(testerPoint(x, y), 0, 1) }

func release(tt *ui.Tester, x, y float32) { tt.ReleaseButton(testerPoint(x, y), 0) }

func scroll(tt *ui.Tester, x, y, dx, dy float32) { tt.Scroll(testerPoint(x, y), dx, dy) }

func dropFiles(tt *ui.Tester, x, y float32, paths ...string) bool {
	return tt.DropFiles(testerPoint(x, y), paths...)
}
