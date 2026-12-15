package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const cellSize = 8

type frameInfo struct {
	File string  `json:"file"`
	T    float64 `json:"t"`
}

type signature struct {
	cols, rows int
	cells      []float64
}

type box struct{ X0, Y0, X1, Y1 int }

func (b box) String() string {
	return fmt.Sprintf("x=%d y=%d w=%d h=%d", b.X0, b.Y0, b.X1-b.X0, b.Y1-b.Y0)
}

type diffResult struct {
	count int
	box   box
}

type transient struct {
	Start    float64 `json:"start"`
	Duration float64 `json:"durationMs"`
	Box      string  `json:"box"`
	Cells    int     `json:"cells"`
	Step     string  `json:"step"`
	Files    string  `json:"files"`
	Recurs   int     `json:"recurs"`
	key      string
}

type event struct {
	T      float64         `json:"t"`
	K      string          `json:"k"`
	ID     int             `json:"id"`
	N      string          `json:"n"`
	P      string          `json:"p"`
	Txt    string          `json:"txt"`
	A      string          `json:"a"`
	Old    *string         `json:"old"`
	V      *string         `json:"v"`
	Label  string          `json:"label"`
	Score  float64         `json:"score"`
	Input  bool            `json:"input"`
	Src    json.RawMessage `json:"src"`
	Dur    float64         `json:"dur"`
	Block  float64         `json:"block"`
	Msg    string          `json:"msg"`
	URL    string          `json:"url"`
	Name   string          `json:"name"`
	Box    []int           `json:"box"`
	Script []string        `json:"scripts"`
	Loader bool            `json:"loader"`
}

type finding struct {
	Kind   string  `json:"kind"`
	T      float64 `json:"t"`
	Step   string  `json:"step"`
	Detail string  `json:"detail"`
	Count  int     `json:"count"`
}

type report struct {
	Dir         string      `json:"dir"`
	Frames      int         `json:"frames"`
	DurationMs  float64     `json:"durationMs"`
	Transients  []transient `json:"transients"`
	Findings    []finding   `json:"findings"`
	LayoutShift float64     `json:"layoutShiftTotal"`
	Logs        []finding   `json:"logs"`
}

func loadSignature(path string) (signature, image.Image, error) {
	file, err := os.Open(path)
	if err != nil {
		return signature{}, nil, err
	}
	defer file.Close()
	img, err := png.Decode(file)
	if err != nil {
		return signature{}, nil, err
	}
	bounds := img.Bounds()
	cols := (bounds.Dx() + cellSize - 1) / cellSize
	rows := (bounds.Dy() + cellSize - 1) / cellSize
	sig := signature{cols: cols, rows: rows, cells: make([]float64, cols*rows)}
	counts := make([]float64, cols*rows)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			lum := (0.2126*float64(r) + 0.7152*float64(g) + 0.0722*float64(b)) / 257
			i := ((y-bounds.Min.Y)/cellSize)*cols + (x-bounds.Min.X)/cellSize
			sig.cells[i] += lum
			counts[i]++
		}
	}
	for i := range sig.cells {
		if counts[i] > 0 {
			sig.cells[i] /= counts[i]
		}
	}
	return sig, img, nil
}

func diff(a, b signature) diffResult {
	if a.cols != b.cols || a.rows != b.rows {
		return diffResult{count: a.cols * a.rows, box: box{0, 0, a.cols * cellSize, a.rows * cellSize}}
	}
	result := diffResult{box: box{math.MaxInt, math.MaxInt, -1, -1}}
	for i := range a.cells {
		if math.Abs(a.cells[i]-b.cells[i]) > 6 {
			result.count++
			x, y := (i%a.cols)*cellSize, (i/a.cols)*cellSize
			result.box.X0 = min(result.box.X0, x)
			result.box.Y0 = min(result.box.Y0, y)
			result.box.X1 = max(result.box.X1, x+cellSize)
			result.box.Y1 = max(result.box.Y1, y+cellSize)
		}
	}
	return result
}

func readJSONLines[T any](path string) []T {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	var items []T
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4<<20), 4<<20)
	for scanner.Scan() {
		var item T
		if json.Unmarshal(scanner.Bytes(), &item) == nil {
			items = append(items, item)
		}
	}
	return items
}

func copyFile(src, dst string) {
	in, err := os.Open(src)
	if err != nil {
		return
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return
	}
	defer out.Close()
	io.Copy(out, in)
}

type stepIndex struct {
	times  []float64
	labels []string
}

func (s stepIndex) at(t float64) string {
	i := sort.SearchFloat64s(s.times, t+0.001) - 1
	if i < 0 {
		return "(page load)"
	}
	return s.labels[i]
}

func analyze(dir string, threshold time.Duration) (report, error) {
	rep := report{Dir: dir}
	frames := readJSONLines[frameInfo](filepath.Join(dir, "frames.jsonl"))
	sort.SliceStable(frames, func(i, j int) bool { return frames[i].T < frames[j].T })
	events := readJSONLines[event](filepath.Join(dir, "events.jsonl"))
	logs := readJSONLines[event](filepath.Join(dir, "logs.jsonl"))
	sort.SliceStable(events, func(i, j int) bool { return events[i].T < events[j].T })
	var steps stepIndex
	for _, e := range events {
		if e.K == "step" || e.K == "mark" || e.K == "sh-output" || e.K == "spawn-done" {
			steps.times = append(steps.times, e.T)
			steps.labels = append(steps.labels, e.Label)
		}
	}
	inShot := screenshotWindows(events)
	rep.Frames = len(frames)
	if len(frames) > 1 {
		rep.DurationMs = frames[len(frames)-1].T - frames[0].T
	}
	limit := float64(threshold.Milliseconds())
	sigs := make([]signature, len(frames))
	for i, f := range frames {
		sig, _, err := loadSignature(filepath.Join(dir, "frames", f.File))
		if err == nil {
			sigs[i] = sig
		}
	}
	outDir := filepath.Join(dir, "transients")
	os.RemoveAll(outDir)
	os.MkdirAll(outDir, 0o755)
	for i := 1; i < len(frames); i++ {
		change := diff(sigs[i-1], sigs[i])
		if change.count < 2 || inShot(frames[i].T) {
			continue
		}
		for j := i + 1; j < len(frames) && frames[j].T-frames[i].T <= limit; j++ {
			back := diff(sigs[i-1], sigs[j])
			if back.count <= change.count/10 {
				n := len(rep.Transients) + 1
				prefix := fmt.Sprintf("%03d", n)
				copyFile(filepath.Join(dir, "frames", frames[i-1].File), filepath.Join(outDir, prefix+"-a-before.png"))
				copyFile(filepath.Join(dir, "frames", frames[i].File), filepath.Join(outDir, prefix+"-b-during.png"))
				copyFile(filepath.Join(dir, "frames", frames[j].File), filepath.Join(outDir, prefix+"-c-after.png"))
				rep.Transients = append(rep.Transients, transient{
					Start:    frames[i].T,
					Duration: math.Round(frames[j].T - frames[i].T),
					Box:      change.box.String(),
					Cells:    change.count,
					Step:     steps.at(frames[i].T),
					Files:    "transients/" + prefix + "-{a-before,b-during,c-after}.png",
					key:      fmt.Sprintf("%d,%d,%d,%d", change.box.X0/16, change.box.Y0/16, change.box.X1/16, change.box.Y1/16),
				})
				i = j
				break
			}
		}
	}
	recurring := map[string]int{}
	for _, t := range rep.Transients {
		recurring[t.key]++
	}
	for i := range rep.Transients {
		rep.Transients[i].Recurs = recurring[rep.Transients[i].key]
	}
	rep.Findings = analyzeEvents(events, steps, limit)
	for _, e := range events {
		if e.K == "shift" && !e.Input {
			rep.LayoutShift += e.Score
		}
	}
	for _, l := range logs {
		rep.Logs = append(rep.Logs, finding{Kind: l.K, T: l.T, Step: steps.at(l.T), Detail: strings.TrimSpace(l.Msg + " " + l.URL)})
	}
	return rep, nil
}

const screenshotSettle = 100

func screenshotWindows(events []event) func(float64) bool {
	type window struct{ from, to float64 }
	var windows []window
	start := -1.0
	for _, e := range events {
		switch {
		case e.K == "step" && strings.HasPrefix(e.Label, "shot "):
			start = e.T
		case e.K == "shot-done" && start >= 0:
			windows = append(windows, window{start, e.T + screenshotSettle})
			start = -1
		}
	}
	return func(t float64) bool {
		for _, w := range windows {
			if t >= w.from && t <= w.to {
				return true
			}
		}
		return false
	}
}

func strOr(p *string) string {
	if p == nil {
		return "∅"
	}
	return *p
}

func analyzeEvents(events []event, steps stepIndex, limit float64) []finding {
	var findings []finding
	added := map[int]event{}
	removed := map[int]event{}
	attrs := map[string]event{}
	texts := map[int]event{}
	wasted := map[string]int{}
	churn := map[string]int{}
	hidden := 0
	loaderChurn := 0
	for _, e := range events {
		if e.Loader && (e.K == "add" || e.K == "remove") {
			loaderChurn++
			continue
		}
		switch e.K {
		case "add":
			churn[e.P]++
			if r, ok := removed[e.ID]; ok && e.T-r.T <= limit {
				findings = append(findings, finding{Kind: "remount", T: e.T, Step: steps.at(e.T), Detail: fmt.Sprintf("%s detached and re-attached after %.0fms", e.N, e.T-r.T)})
			}
			added[e.ID] = e
		case "remove":
			churn[e.P]++
			if a, ok := added[e.ID]; ok && e.T-a.T <= limit && e.T-a.T > 0 && strings.Contains(a.N, "head>") {
				hidden++
			} else if ok && e.T-a.T <= limit && e.T-a.T > 0 {
				detail := fmt.Sprintf("%s lived %.0fms", a.N, e.T-a.T)
				if a.Txt != "" {
					detail += fmt.Sprintf(" text=%q", a.Txt)
				}
				if a.Box != nil {
					detail += fmt.Sprintf(" box=%v", a.Box)
				} else {
					detail += " (not laid out)"
				}
				findings = append(findings, finding{Kind: "flash-element", T: a.T, Step: steps.at(a.T), Detail: detail})
			}
			removed[e.ID] = e
			delete(added, e.ID)
		case "attr":
			key := fmt.Sprintf("%d/%s", e.ID, e.A)
			if prev, ok := attrs[key]; ok && e.T-prev.T <= limit && strOr(e.V) == strOr(prev.Old) && e.T-prev.T > 0 {
				findings = append(findings, finding{Kind: "attr-blip", T: prev.T, Step: steps.at(prev.T), Detail: fmt.Sprintf("%s @%s %q→%q→back after %.0fms", e.N, e.A, strOr(prev.Old), strOr(prev.V), e.T-prev.T)})
			}
			attrs[key] = e
		case "text":
			if prev, ok := texts[e.ID]; ok && e.T-prev.T <= limit && strOr(e.V) == strOr(prev.Old) && e.T-prev.T > 0 {
				findings = append(findings, finding{Kind: "text-blip", T: prev.T, Step: steps.at(prev.T), Detail: fmt.Sprintf("%s %q→%q→back after %.0fms", e.N, strOr(prev.Old), strOr(prev.V), e.T-prev.T)})
			}
			texts[e.ID] = e
		case "attr-same", "text-same":
			wasted[e.N+" "+e.A]++
		case "shift":
			if !e.Input && e.Score >= 0.001 {
				findings = append(findings, finding{Kind: "layout-shift", T: e.T, Step: steps.at(e.T), Detail: fmt.Sprintf("score %.4f %s", e.Score, string(e.Src))})
			}
		case "loaf":
			if e.Dur >= 100 {
				findings = append(findings, finding{Kind: "long-frame", T: e.T, Step: steps.at(e.T), Detail: fmt.Sprintf("%.0fms (blocking %.0fms) %s", e.Dur, e.Block, strings.Join(e.Script, "; "))})
			}
		case "frame-gap":
			if e.Dur >= 100 {
				findings = append(findings, finding{Kind: "frame-gap", T: e.T, Step: steps.at(e.T), Detail: fmt.Sprintf("no frame for %.0fms", e.Dur)})
			}
		case "slow-input":
			findings = append(findings, finding{Kind: "slow-input", T: e.T, Step: steps.at(e.T), Detail: fmt.Sprintf("%s on %s took %.0fms", e.Name, e.N, e.Dur)})
		case "error":
			findings = append(findings, finding{Kind: "page-error", T: e.T, Step: steps.at(e.T), Detail: e.Msg})
		case "step-error":
			findings = append(findings, finding{Kind: "step-error", T: e.T, Step: e.Label, Detail: e.Label})
		}
	}
	if loaderChurn > 0 {
		findings = append(findings, finding{Kind: "loader-churn", Count: loaderChurn, Detail: fmt.Sprintf("%d module preload, prefetch, import map and hydration-data nodes added or removed by the framework's loader (expected, not visible)", loaderChurn)})
	}
	if hidden > 0 {
		findings = append(findings, finding{Kind: "head-churn", Count: hidden, Detail: fmt.Sprintf("%d elements in <head> added and removed within the threshold", hidden)})
	}
	for key, count := range wasted {
		if count >= 20 {
			findings = append(findings, finding{Kind: "wasted-writes", Count: count, Detail: fmt.Sprintf("%s rewritten with an identical value %d times", key, count)})
		}
	}
	for parent, count := range churn {
		if count >= 200 {
			findings = append(findings, finding{Kind: "dom-churn", Count: count, Detail: fmt.Sprintf("%s had %d child insertions/removals", parent, count)})
		}
	}
	return findings
}

func writeReport(rep report) error {
	data, _ := json.MarshalIndent(rep, "", "  ")
	if err := os.WriteFile(filepath.Join(rep.Dir, "report.json"), data, 0o644); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Redraw report: %s\n\n", rep.Dir)
	fmt.Fprintf(&b, "%d frames over %.1fs. Layout shift total (without input): %.4f.\n\n", rep.Frames, rep.DurationMs/1000, rep.LayoutShift)
	fmt.Fprintf(&b, "## Short-lived visual states (%d)\n\n", len(rep.Transients))
	for _, t := range rep.Transients {
		recurs := ""
		if t.Recurs >= 4 {
			recurs = fmt.Sprintf(" — recurs %d× in the same place, likely an animation or caret", t.Recurs)
		}
		fmt.Fprintf(&b, "- %.0fms, %d cells, %s, during `%s`%s → %s\n", t.Duration, t.Cells, t.Box, t.Step, recurs, t.Files)
	}
	byKind := map[string][]finding{}
	var kinds []string
	for _, f := range rep.Findings {
		if _, ok := byKind[f.Kind]; !ok {
			kinds = append(kinds, f.Kind)
		}
		byKind[f.Kind] = append(byKind[f.Kind], f)
	}
	sort.Strings(kinds)
	for _, kind := range kinds {
		list := byKind[kind]
		fmt.Fprintf(&b, "\n## %s (%d)\n\n", kind, len(list))
		for i, f := range list {
			if i == 40 {
				fmt.Fprintf(&b, "- … %d more in report.json\n", len(list)-40)
				break
			}
			step := ""
			if f.Step != "" {
				step = " during `" + f.Step + "`"
			}
			fmt.Fprintf(&b, "- %s%s\n", f.Detail, step)
		}
	}
	if len(rep.Logs) > 0 {
		fmt.Fprintf(&b, "\n## Console, exceptions and failed requests (%d)\n\n", len(rep.Logs))
		for _, l := range rep.Logs {
			fmt.Fprintf(&b, "- %s: %s during `%s`\n", l.Kind, l.Detail, l.Step)
		}
	}
	return os.WriteFile(filepath.Join(rep.Dir, "report.md"), []byte(b.String()), 0o644)
}
