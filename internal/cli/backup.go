package cli

import (
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"
)

func backupCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "backup <sandbox> [file]",
		GroupID:           "sandbox",
		Short:             "Download a stopped sandbox's disk to a file",
		Long:              "Saves a stopped sandbox's whole disk to a file on this computer, compressed and without its empty space. Nothing is kept on the server. ent restore makes a new sandbox from the file. The file is named after the sandbox and the time unless you give one.",
		Example:           "  ent backup my-app\n  ent backup my-app ~/backups/my-app.ent-backup",
		Args:              cobra.RangeArgs(1, 2),
		ValidArgsFunction: completeSandbox,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			path := args[0] + "-" + time.Now().UTC().Format("20060102-150405") + ".ent-backup"
			if len(args) == 2 {
				path = args[1]
			}
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return err
			}
			start := time.Now()
			counted := &byteCounter{w: f}
			stop := showTransfer("downloading", counted)
			n, err := c.DownloadBackup(cmd.Context(), args[0], counted)
			stop()
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				os.Remove(path)
				return err
			}
			success("saved %s to %s %s", bold(args[0]), path, dim(fmt.Sprintf("(%s in %s)", sizeText(n), time.Since(start).Round(time.Second))))
			return nil
		},
	}
}

func restoreCmd() *cobra.Command {
	var name, size string
	cmd := &cobra.Command{
		Use:     "restore <file>",
		GroupID: "sandbox",
		Short:   "Make a new sandbox from a backup file",
		Long:    "Uploads a file made by ent backup and creates a new, stopped sandbox from it. Start it with ent start.",
		Example: "  ent restore my-app-20261216-120000.ent-backup --name my-app-2",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			f, err := os.Open(args[0])
			if err != nil {
				return err
			}
			defer f.Close()
			counted := &byteCounter{r: f}
			stop := showTransfer("uploading", counted)
			sb, err := c.RestoreSandbox(cmd.Context(), counted, name, size)
			stop()
			if err != nil {
				return err
			}
			return output(sb, func() { success("restored %s; start it with ent start %s", bold(sb.Name), sb.Name) })
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "name of the new sandbox")
	cmd.Flags().StringVarP(&size, "size", "s", "", "size of the new sandbox; its disk grows to fit the backup")
	return cmd
}

type byteCounter struct {
	w io.Writer
	r io.Reader
	n atomic.Int64
}

func (b *byteCounter) Write(p []byte) (int, error) {
	n, err := b.w.Write(p)
	b.n.Add(int64(n))
	return n, err
}

func (b *byteCounter) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.n.Add(int64(n))
	return n, err
}

func showTransfer(verb string, b *byteCounter) func() {
	if wantJSON() || !colorOn() {
		return func() {}
	}
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				fmt.Fprint(os.Stderr, "\r\033[K")
				return
			case <-t.C:
				fmt.Fprintf(os.Stderr, "\r\033[K%s %s", verb, sizeText(b.n.Load()))
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", n>>10)
}
