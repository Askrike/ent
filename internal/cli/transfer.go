package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Askrike/ent/internal/agentproto"
	"github.com/Askrike/ent/internal/client"
)

func gitFiles(dir string, withGit bool) ([]string, bool) {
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
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil && withGit {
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

func walkAll(dir string) []string {
	var files []string
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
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

const remoteMissingExitCode = 66

func remoteDisplay(path string) string {
	if strings.HasPrefix(path, "/") {
		return path
	}
	return "~/" + strings.TrimPrefix(path, "~/")
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func localStat(path string) (os.FileInfo, error) {
	st, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: no such file or directory", path)
	}
	return st, err
}

var scpRemote = regexp.MustCompile(`^([a-z0-9][a-z0-9-]*):(.*)$`)

func pushArgsFromSCPForm(args []string) []string {
	if len(args) != 2 {
		return args
	}
	m := scpRemote.FindStringSubmatch(args[1])
	if m == nil {
		return args
	}
	if _, err := os.Lstat(args[0]); err != nil {
		return args
	}
	if _, err := os.Lstat(args[1]); err == nil {
		return args
	}
	if m[2] == "" {
		return []string{m[1], args[0]}
	}
	return []string{m[1], args[0], m[2]}
}

func pullArgsFromSCPForm(args []string) []string {
	if len(args) < 1 || len(args) > 2 {
		return args
	}
	m := scpRemote.FindStringSubmatch(args[0])
	if m == nil || m[2] == "" {
		return args
	}
	return append([]string{m[1], m[2]}, args[1:]...)
}

func pushCmd() *cobra.Command {
	var all, noGit bool
	cmd := &cobra.Command{
		Use:        "push <sandbox> <local-path> [remote-path]",
		SuggestFor: []string{"upload", "cp", "copy", "scp"},
		GroupID:    "access",
		Short:      "Copy a local file or directory into a sandbox",
		Long: "Copies a file or a directory into the sandbox. Relative remote paths are relative to /home/user, and the default is the local name.\n" +
			"A file pushed onto a directory, or onto a path ending in /, lands inside it, like cp.\n" +
			"A directory's contents are copied into remote-path. In a git repository that means the files git does not ignore, tracked or not, plus .git so you can keep committing in the sandbox (--no-git leaves it out). Elsewhere it is every file except node_modules, .venv and target. --all copies every file, .git included.",
		Example:           "  ent push mossy-oak .\n  ent push mossy-oak ./site www\n  ent push mossy-oak .env app/.env\n  ent push mossy-oak notes.txt /tmp/\n  ent push notes.txt mossy-oak:/tmp/",
		Args:              cobra.RangeArgs(2, 3),
		ValidArgsFunction: completeSandboxThenFiles,
		RunE: func(cmd *cobra.Command, args []string) error {
			args = pushArgsFromSCPForm(args)
			c, err := mustClient()
			if err != nil {
				return err
			}
			st, err := localStat(args[1])
			if err != nil {
				return err
			}
			local, err := filepath.Abs(args[1])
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
			files, isGit := gitFiles(local, !noGit)
			switch {
			case all:
				files = walkAll(local)
			case !isGit:
				files = walkFiles(local)
				if !wantJSON() {
					info("%s is not a git repository, so every file is copied", args[1])
				}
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
			script := fmt.Sprintf("mkdir -p %[1]s && tar --warning=no-timestamp -xzf - -C %[1]s", shellQuote(remote))
			code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: script}, agentproto.ExecIO{Stdin: pr, Stdout: os.Stdout, Stderr: os.Stderr})
			if err != nil || code != 0 {
				return exitWith(code, err)
			}
			return output(map[string]any{"files": len(files), "remote": remote}, func() {
				success("pushed %s to %s:%s", plural(len(files), "file"), args[0], remoteDisplay(remote))
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "copy every file, ignored ones and .git included")
	cmd.Flags().BoolVar(&noGit, "no-git", false, "leave out the .git directory of a repository")
	return cmd
}

func pullCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:        "pull <sandbox> <remote-path> [local-path]",
		SuggestFor: []string{"download", "cp", "copy", "scp"},
		GroupID:    "access",
		Short:      "Copy a file or directory out of a sandbox",
		Long: "Copies a file or directory out of the sandbox, like cp: into local-path when it is a directory or ends in /, otherwise to local-path itself.\n" +
			"Without local-path it lands in the current directory. Relative remote paths are relative to /home/user.",
		Example: "  ent pull mossy-oak mumis/dist ./dist\n  ent pull mossy-oak /var/log/syslog .\n  ent pull mossy-oak app/main.py ./old-main.py\n  ent pull mossy-oak:app/main.py ./old-main.py",
		Args: func(cmd *cobra.Command, args []string) error {
			return cobra.RangeArgs(2, 3)(cmd, pullArgsFromSCPForm(args))
		},
		ValidArgsFunction: completeSandboxThenFiles,
		RunE: func(cmd *cobra.Command, args []string) error {
			args = pullArgsFromSCPForm(args)
			c, err := mustClient()
			if err != nil {
				return err
			}
			dest, rename := ".", false
			if len(args) == 3 {
				dest = args[2]
				st, err := os.Stat(dest)
				rename = !strings.HasSuffix(dest, "/") && (err != nil || !st.IsDir())
			}
			remote := strings.TrimRight(args[1], "/")
			if remote == "" {
				remote = "/"
			}
			script := fmt.Sprintf("p=%[1]s; [ -e \"$p\" ] || exit %[2]d; cd \"$(dirname \"$p\")\" && tar -czf - \"$(basename \"$p\")\"", shellQuote(remote), remoteMissingExitCode)
			conn, err := c.Connect(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			defer conn.Close()
			pr, pw := io.Pipe()
			extractErr := make(chan error, 1)
			count := 0
			go func() {
				n, err := extractTar(pr, dest, rename)
				count = n
				io.Copy(io.Discard, pr)
				extractErr <- err
			}()
			code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: script}, agentproto.ExecIO{Stdout: pw, Stderr: os.Stderr})
			pw.Close()
			xerr := <-extractErr
			if err == nil && code == remoteMissingExitCode {
				return fmt.Errorf("%s:%s does not exist", args[0], remoteDisplay(remote))
			}
			if err == nil && code == 0 && xerr != nil {
				err = xerr
			}
			if err != nil || code != 0 {
				return exitWith(code, err)
			}
			return output(map[string]any{"files": count, "local": dest}, func() {
				if rename {
					success("pulled %s to %s", plural(count, "file"), dest)
				} else {
					success("pulled %s into %s", plural(count, "file"), dest)
				}
			})
		},
	}
	return cmd
}

func extractTar(r io.Reader, dest string, rename bool) (int, error) {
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
		name := filepath.FromSlash(hdr.Name)
		if rename {
			_, rest, _ := strings.Cut(strings.TrimPrefix(hdr.Name, "./"), "/")
			name = filepath.FromSlash(rest)
		}
		target := filepath.Join(root, name)
		if target != root && !strings.HasPrefix(target, root+string(os.PathSeparator)) {
			return n, fmt.Errorf("refusing to extract %s outside %s", hdr.Name, dest)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return n, err
			}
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
	var placed bytes.Buffer
	code, err := agentproto.RunExec(conn, agentproto.Exec{Shell: pushFileScript(remote, filepath.Base(local), mode)}, agentproto.ExecIO{Stdin: f, Stdout: &placed, Stderr: os.Stderr})
	if err != nil || code != 0 {
		return exitWith(code, err)
	}
	target := firstNonEmpty(placed.String(), remote)
	return output(map[string]any{"files": 1, "remote": target}, func() {
		success("pushed %s to %s:%s", filepath.Base(local), sandbox, remoteDisplay(target))
	})
}

func pushFileScript(remote, name string, mode os.FileMode) string {
	return fmt.Sprintf("t=%[1]s; case \"$t\" in */) mkdir -p \"$t\";; esac; [ -d \"$t\" ] && t=\"${t%%/}/\"%[2]s; mkdir -p \"$(dirname \"$t\")\" && cat > \"$t\" && chmod %[3]o \"$t\" && printf %%s \"$t\"", shellQuote(remote), shellQuote(name), mode)
}
