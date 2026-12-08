package cli

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/anforsm/bat.dev/internal/agentproto"
	"github.com/anforsm/bat.dev/internal/client"
)

func gitFiles(dir string) ([]string, bool) {
	out, err := exec.Command("git", "-C", dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return nil, false
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, f)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		filepath.WalkDir(filepath.Join(dir, ".git"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(dir, p)
				files = append(files, rel)
			}
			return nil
		})
	}
	return files, true
}

func walkFiles(dir string) []string {
	var files []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".venv" || d.Name() == "target") && p != dir {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			files = append(files, rel)
		}
		return nil
	})
	return files
}

func writeTar(w io.Writer, dir string, files []string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	for _, rel := range files {
		p := filepath.Join(dir, rel)
		st, err := os.Lstat(p)
		if err != nil {
			continue
		}
		link := ""
		if st.Mode()&os.ModeSymlink != 0 {
			link, _ = os.Readlink(p)
		} else if !st.Mode().IsRegular() {
			continue
		}
		hdr, err := tar.FileInfoHeader(st, link)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if st.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(tw, f)
			f.Close()
			if err != nil {
				return err
			}
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func pushCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use:               "push <sandbox> <local-path> [remote-path]",
		GroupID:           "access",
		Short:             "Copy a local file or directory into a sandbox (git-tracked files by default)",
		Example:           "  bat push salty-sloop .\n  bat push salty-sloop ./site www\n  bat push salty-sloop .env app/.env",
		Args:              cobra.RangeArgs(2, 3),
		ValidArgsFunction: completeSandboxThenFiles,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			local, err := filepath.Abs(args[1])
			if err != nil {
				return err
			}
			st, err := os.Stat(local)
			if err != nil {
				return err
			}
			remote := filepath.Base(local)
			if len(args) == 3 {
				remote = args[2]
			}
			if st.Mode().IsRegular() {
				return pushFile(cmd.Context(), c, args[0], local, remote, st.Mode().Perm())
			}
			if !st.IsDir() {
				return fmt.Errorf("%s is not a file or directory", args[1])
			}
			files, isGit := gitFiles(local)
			if all || !isGit {
				files = walkFiles(local)
			}
			pr, pw := io.Pipe()
			go func() {
				pw.CloseWithError(writeTar(pw, local, files))
			}()
			conn, err := c.Connect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			defer conn.Close()
			script := fmt.Sprintf("mkdir -p %[1]s && tar -xzf - -C %[1]s", shellQuote(remote))
			code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: script}, agentproto.ExecIO{Stdin: pr, Stdout: os.Stdout, Stderr: os.Stderr})
			if err == nil && code == 0 && !wantJSON() {
				success("pushed %d files to %s:~/%s", len(files), args[0], remote)
			}
			if wantJSON() && err == nil && code == 0 {
				printJSON(map[string]any{"files": len(files), "remote": remote})
			}
			return exitWith(code, err)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "copy every file, not only git-tracked ones")
	return cmd
}

func pullCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:               "pull <sandbox> <remote-path> [local-dir]",
		GroupID:           "access",
		Short:             "Copy a file or directory out of a sandbox",
		Example:           "  bat pull salty-sloop mumis/dist ./dist\n  bat pull salty-sloop /var/log/syslog .",
		Args:              cobra.RangeArgs(2, 3),
		ValidArgsFunction: completeSandboxThenFiles,
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := mustClient()
			if err != nil {
				return err
			}
			dest := "."
			if len(args) == 3 {
				dest = args[2]
			}
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
			remote := strings.TrimRight(args[1], "/")
			script := fmt.Sprintf("cd \"$(dirname %[1]s)\" && tar -czf - \"$(basename %[1]s)\"", shellQuote(remote))
			conn, err := c.Connect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			defer conn.Close()
			pr, pw := io.Pipe()
			extractErr := make(chan error, 1)
			count := 0
			go func() {
				n, err := extractTar(pr, dest)
				count = n
				io.Copy(io.Discard, pr)
				extractErr <- err
			}()
			code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: script}, agentproto.ExecIO{Stdout: pw, Stderr: os.Stderr})
			pw.Close()
			xerr := <-extractErr
			if err == nil && code == 0 && xerr != nil {
				err = xerr
			}
			if err == nil && code == 0 && !wantJSON() {
				success("pulled %d files into %s", count, dest)
			}
			return exitWith(code, err)
		},
	}
	return cmd
}

func extractTar(r io.Reader, dest string) (int, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return 0, err
	}
	tr := tar.NewReader(gz)
	root, _ := filepath.Abs(dest)
	n := 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
		target := filepath.Join(root, filepath.FromSlash(hdr.Name))
		if target != root && !strings.HasPrefix(target, root+string(os.PathSeparator)) {
			return n, fmt.Errorf("refusing to extract %s outside %s", hdr.Name, dest)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			os.MkdirAll(target, 0o755)
		case tar.TypeReg:
			os.MkdirAll(filepath.Dir(target), 0o755)
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return n, err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return n, err
			}
			f.Close()
			n++
		case tar.TypeSymlink:
			os.MkdirAll(filepath.Dir(target), 0o755)
			os.Remove(target)
			os.Symlink(hdr.Linkname, target)
		}
	}
}

func pushFile(ctx context.Context, c *client.Client, sandbox, local, remote string, mode os.FileMode) error {
	f, err := os.Open(local)
	if err != nil {
		return err
	}
	defer f.Close()
	conn, err := c.Connect(ctx, sandbox)
	if err != nil {
		return err
	}
	defer conn.Close()
	script := fmt.Sprintf("mkdir -p \"$(dirname %[1]s)\" && cat > %[1]s && chmod %[2]o %[1]s", shellQuote(remote), mode)
	code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: script}, agentproto.ExecIO{Stdin: f, Stdout: os.Stdout, Stderr: os.Stderr})
	if err == nil && code == 0 {
		if wantJSON() {
			printJSON(map[string]any{"files": 1, "remote": remote})
		} else {
			success("pushed %s to %s:~/%s", filepath.Base(local), sandbox, strings.TrimPrefix(remote, "~/"))
		}
	}
	return exitWith(code, err)
}
