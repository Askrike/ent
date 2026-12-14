package worker

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"time"
)

const (
	serialLogName = "serial.log"
	serialLogCap  = 4 << 20
	serialLineMax = 64 << 10
)

type cappedLog struct {
	path  string
	limit int64
	f     *os.File
	size  int64
}

func openCappedLog(path string, limit int64) (*cappedLog, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &cappedLog{path: path, limit: limit, f: f, size: st.Size()}, nil
}

func (l *cappedLog) Write(p []byte) (int, error) {
	total := len(p)
	if int64(len(p)) > l.limit {
		p = p[int64(len(p))-l.limit:]
	}
	if l.size+int64(len(p)) > l.limit {
		if err := l.rotate(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	if err != nil {
		return n, err
	}
	return total, nil
}

func (l *cappedLog) rotate() error {
	l.f.Close()
	os.Rename(l.path, l.path+".1")
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	l.f, l.size = f, 0
	return nil
}

func (l *cappedLog) Close() error { return l.f.Close() }

type lineSplitter struct {
	buf    []byte
	onLine func(string)
}

func (s *lineSplitter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			s.buf = append(s.buf, p...)
			if len(s.buf) > serialLineMax {
				s.onLine(string(s.buf))
				s.buf = s.buf[:0]
			}
			break
		}
		s.buf = append(s.buf, p[:i]...)
		s.onLine(string(s.buf))
		s.buf = s.buf[:0]
		p = p[i+1:]
	}
	return n, nil
}

func rotateSerialLog(dir string) {
	path := filepath.Join(dir, serialLogName)
	if fileExists(path) {
		os.Rename(path, path+".1")
	}
}

func drainSerial(dir string, pid int, onLine func(string)) {
	sock := filepath.Join(runDir(dir), serialSocketName)
	logPath := filepath.Join(dir, serialLogName)
	var lines *lineSplitter
	if onLine != nil {
		lines = &lineSplitter{onLine: onLine}
	}
	for pidAlive(pid, dir) {
		conn, err := dialSocket(sock, 2*time.Second)
		if err != nil {
			time.Sleep(200 * time.Millisecond)
			continue
		}
		log, err := openCappedLog(logPath, serialLogCap)
		if err != nil {
			conn.Close()
			return
		}
		var w io.Writer = log
		if lines != nil {
			w = io.MultiWriter(log, lines)
		}
		io.Copy(w, conn)
		conn.Close()
		log.Close()
	}
}
