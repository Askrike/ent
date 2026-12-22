package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"
)

const usage = `redraw records every frame Chrome paints for a page, together with every DOM mutation,
layout shift, long animation frame, console error and failed request, and reports visual states
that last only a few milliseconds.

  redraw record  [flags]          record into --out
  redraw analyze [--transient 150ms] DIR
  redraw run     [flags]          record, then analyze and build the state graph
  redraw states  [--transient 150ms] DIR   state machine of the page: states.html, states.json

Steps (--steps FILE, one per line): goto URL, click SEL, dblclick SEL, tap SEL, hover SEL,
type SEL TEXT, fill SEL TEXT, keys TEXT, press KEY (Enter, Escape, Meta+k, ...), wait MS,
waitfor SEL [MS], waitgone SEL [MS], expect SEL [MS], eval JS, viewport W H [mobile],
throttle none|offline|slow3g|fast3g, media light|dark, reload, back, forward,
scroll SEL DY, mark LABEL, probe NAME[:TAIL] SELECTOR (add or replace a state probe; - removes it), shot NAME, sh CMD (run a shell command and wait for it),
spawn CMD (start a shell command and go on), copycookies FROM_URL TO_URL (sign a local dev server in
with the live site's cookies). A selector is CSS or text=Visible text.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	command := os.Args[1]
	flags := flag.NewFlagSet(command, flag.ExitOnError)
	var opts recordOptions
	flags.StringVar(&opts.endpoint, "cdp", "http://127.0.0.1:9222", "Chrome DevTools endpoint")
	flags.StringVar(&opts.url, "url", "", "open this URL in a new window")
	flags.StringVar(&opts.attach, "attach", "", "record the existing tab whose URL contains this text instead")
	flags.StringVar(&opts.out, "out", "redraw-"+time.Now().Format("20060102-150405"), "output directory")
	flags.DurationVar(&opts.duration, "duration", 15*time.Second, "how long to record without steps")
	flags.DurationVar(&opts.settle, "settle", 2*time.Second, "how long to keep recording after the last step")
	flags.IntVar(&opts.width, "width", 1280, "viewport width")
	flags.IntVar(&opts.height, "height", 800, "viewport height")
	flags.BoolVar(&opts.mobile, "mobile", false, "emulate a phone (touch, device scale 3)")
	flags.StringVar(&opts.ignore, "ignore", "", "CSS selector whose DOM mutations are only counted")
	flags.StringVar(&opts.steps, "steps", "", "file with steps to drive the page, - for stdin")
	flags.BoolVar(&opts.keepTab, "keep", false, "keep the window open afterwards")
	flags.StringVar(&opts.probes, "probes", "", "file of state probes, one NAME[:TAIL] SELECTOR per line, added to or replacing the defaults")
	flags.Float64Var(&opts.frameScale, "scale", 1, "frame size relative to the viewport")
	threshold := flags.Duration("transient", 150*time.Millisecond, "longest visual state still reported as short-lived")
	flags.Parse(os.Args[2:])
	switch command {
	case "record", "run":
		if opts.url == "" && opts.attach == "" {
			fail(fmt.Errorf("give --url or --attach"))
		}
		if err := record(ctx, opts); err != nil {
			fail(err)
		}
		if command == "run" {
			analyzeAndPrint(opts.out, *threshold)
			statesAndPrint(opts.out, *threshold)
		}
	case "analyze":
		if flags.NArg() != 1 {
			fail(fmt.Errorf("give the recording directory"))
		}
		analyzeAndPrint(flags.Arg(0), *threshold)
	case "states":
		if flags.NArg() != 1 {
			fail(fmt.Errorf("give the recording directory"))
		}
		statesAndPrint(flags.Arg(0), *threshold)
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
}

func analyzeAndPrint(dir string, threshold time.Duration) {
	rep, err := analyze(dir, threshold)
	if err != nil {
		fail(err)
	}
	if err := writeReport(rep); err != nil {
		fail(err)
	}
	counts := map[string]int{}
	for _, f := range rep.Findings {
		counts[f.Kind]++
	}
	fmt.Printf("%s: %d frames, %d short-lived visual states, layout shift %.4f, %d console/network problems, findings %v\n", dir, rep.Frames, len(rep.Transients), rep.LayoutShift, len(rep.Logs), counts)
}

func statesAndPrint(dir string, threshold time.Duration) {
	graph, err := analyzeStates(dir, float64(threshold.Milliseconds()))
	if err != nil {
		fail(err)
	}
	flagged := map[string]int{}
	for _, node := range graph.Nodes {
		for _, flag := range node.Flags {
			flagged[flag]++
		}
	}
	for _, edge := range graph.Edges {
		if edge.Spontaneous > 0 {
			flagged["spontaneous-edges"]++
		}
	}
	fmt.Printf("%s: %d states, %d transitions, %d visits, flagged %v, see %s\n", dir, len(graph.Nodes), len(graph.Edges), len(graph.Timeline), flagged, filepath.Join(dir, "states.html"))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "redraw:", err)
	os.Exit(1)
}
