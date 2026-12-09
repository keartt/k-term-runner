package main

import (
	"image"
	"image/png"
	"os"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// 화면 스냅샷 (창 없이 PNG 로 그려서 디자인 확인): SHOT=경로.png [VIEW=ports|form] go test -run TestShot
func TestShot(t *testing.T) {
	out := os.Getenv("SHOT")
	if out == "" {
		t.Skip()
	}
	a := &App{children: map[string]*child{}, pending: map[string]*pendingLog{}}
	u := newUI(a)
	u.procs = []Proc{
		{ID: "a", Name: "api-server", Cmd: "java -jar api.jar --spring.profiles.active=dev", Cwd: "/Users/me/work/api"},
		{ID: "b", Name: "batch", Cmd: "java -jar batch.jar"},
	}
	u.running["a"] = true
	u.currentID, u.today, u.day, u.ready = "a", "2026-12-09", "2026-12-09", true
	u.dayList = []Day{{"2026-12-09", 123456}, {"2026-12-08", 5 << 20}, {"2026-12-07", 2048}}
	u.lines = []string{
		"2026-12-09 10:00:00.123  INFO 1234 --- [main] c.e.Application : Starting Application",
		"2026-12-09 10:00:01.456 DEBUG 1234 --- [main] o.s.b.SpringApplication : debug message",
		"2026-12-09 10:00:02.000  WARN 1234 --- [main] o.h.e.j.e.i.JdbcEnvironmentInitiator : HHH000342",
		"2026-12-09 10:00:03.000 ERROR 1234 --- [main] o.s.boot.SpringApplication : Application run failed",
		"java.lang.IllegalStateException: 한글 메시지",
		"    at com.example.Foo.bar(Foo.java:42)",
		"    at com.example.Foo.main(Foo.java:10)",
		"Caused by: java.io.IOException: disk",
		"    ... 3 more",
		"2026-12-09 10:00:03.500  WARN 1234 --- [main] c.e.Other : second warning",
		"java.lang.RuntimeException: wrapped",
		"    at com.example.Bar.run(Bar.java:7)",
		"[k-term] 2026-12-09 10:00:04 종료 (exit status 1)",
	}
	switch os.Getenv("VIEW") {
	case "ports":
		u.view = viewPorts
		u.ports = []Port{{8080, "*", 1234, "java"}, {5432, "127.0.0.1", 99, "postgres"}}
	case "sel":
		u.log.selA, u.log.selB = tpos{1, 20}, tpos{4, 12}
		u.log.folded[9] = true
	case "form":
		u.openForm(&u.procs[0])
	}
	sz := image.Pt(2400, 1500)
	w, err := headless.NewWindow(sz.X, sz.Y)
	if err != nil {
		t.Fatal(err)
	}
	ops := new(op.Ops)
	gtx := layout.Context{Ops: ops, Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}, Constraints: layout.Exact(sz), Now: time.Now()}
	for range 3 { // 정렬이 한 프레임 뒤에 정해지는 부분이 있어서 몇 번 그린다
		ops.Reset()
		u.layout(gtx)
	}
	if err := w.Frame(ops); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rectangle{Max: sz})
	if err := w.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Create(out)
	png.Encode(f, img)
	f.Close()
}
