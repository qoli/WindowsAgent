package osdxml

import (
	"image"
	"os"
	"strings"
	"testing"
)

func TestStandaloneExample(t *testing.T) {
	data, e := os.ReadFile("../../Rules/PathOfExileSteam.exe/Intent/overlay.xml")
	if e != nil {
		t.Fatal(e)
	}
	l, e := Parse(data)
	if e != nil || l.Position[0] != 420 || len(l.Tags) != 3 || l.Tags[1].Label != "攻擊速度" || !l.Tags[2].Arrow {
		t.Fatal(l, e)
	}
	ok := "<overlay y=\"0\" x=\"1\"><text>A &amp; B</text></overlay>"
	if l, e = Parse([]byte(ok)); e != nil || l.Summary != "A & B" {
		t.Fatal(l, e)
	}
	for _, s := range []string{ok + ok, "<!!>" + ok, "<?xml version=\"1.0\"?>" + ok, "<overlay/>", strings.Replace(ok, "x=", "z=", 1), strings.Replace(ok, "x=", "y=", 1), strings.Replace(ok, "A", "<link/>", 1), strings.Replace(ok, "A", "&#x202e;", 1), strings.Replace(ok, "A", strings.Repeat("g", 181), 1), strings.Replace(ok, "0", "1001", 1), strings.Replace(ok, "0", "00001", 1), strings.Replace(ok, "</text>", "</text><text>two</text>", 1), strings.Replace(ok, "<text>", "<text onclick=\"x\">", 1)} {
		if _, e := Parse([]byte(s)); e == nil {
			t.Errorf("accepted %s", s)
		}
	}
}

func TestDirectionalArrows(t *testing.T) {
	for _, b := range [][]int{{0, 0, 1000, 1000}, {330, 100, 20, 100}, {910, 800, 910, 520}, {1, 1, 21, 1}} {
		arrow := Tag{Label: "看這裡", Box: b, Arrow: true}
		l := Layout{Position: []int{10, 10}, Summary: "指向圖示", Tags: []Tag{arrow}}
		if !l.Valid() {
			t.Fatal("direction", b)
		}
		size := image.Pt(1920, 1080)
		from, to := arrow.Points(size)
		if !to.In(arrow.Rect(size)) || !from.In(arrow.Bounds(size)) || !arrow.Rect(size).In(image.Rectangle{Max: size}) {
			t.Fatal(b, arrow.Rect(size))
		}
	}
	for _, mark := range []string{
		"<arrow x1='10' y1='10' x2='10' y2='10'>零</arrow>",
		"<arrow x1='10' y1='10' x2='21' y2='21'>短</arrow>",
		"<arrow x1='10' y1='10' x2='21' y2='1010'>遠</arrow>",
		"<arrow x1='10' y1='10' x2='21' y2='180' href='x'>指令</arrow>",
		"<arrow x1='10' y1='10' x2='21' y2='180'></arrow>",
	} {
		if _, err := Parse([]byte("<overlay x='0' y='0'><text>固定</text>" + mark + "</overlay>")); err == nil {
			t.Fatal(mark)
		}
	}
}
