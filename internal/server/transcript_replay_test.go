package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestExportTranscriptEventsForReplay(t *testing.T) {
	pattern, out := os.Getenv("ENT_REPLAY_TRANSCRIPTS"), os.Getenv("ENT_REPLAY_OUT")
	if pattern == "" || out == "" {
		t.Skip("set ENT_REPLAY_TRANSCRIPTS to a glob of Claude Code transcripts and ENT_REPLAY_OUT to a folder")
	}
	paths, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	for i, path := range paths {
		if err := exportTranscript(path, filepath.Join(out, fmt.Sprintf("%05d.ndjson", i))); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("exported %d transcripts", len(paths))
}

func exportTranscript(path, dest string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	defer w.Flush()
	enc := json.NewEncoder(w)
	r := bufio.NewReader(in)
	for {
		line, err := readLongLine(r)
		if len(line) > 0 {
			for _, e := range transcriptEvents(line) {
				if err := enc.Encode(e); err != nil {
					return err
				}
			}
		}
		if err != nil {
			return nil
		}
	}
}
