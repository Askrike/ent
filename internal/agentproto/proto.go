package agentproto

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/anforsm/bat.dev/internal/api"
)

const VsockPort = 1024

const (
	OpPing      = "ping"
	OpExec      = "exec"
	OpTCP       = "tcp"
	OpConfigure = "configure"
	OpStats     = "stats"
	OpResume    = "resume"
	OpListening = "listening"
)

type Request struct {
	Op        string     `json:"op"`
	Exec      *Exec      `json:"exec,omitempty"`
	Port      int        `json:"port,omitempty"`
	Host      string     `json:"host,omitempty"`
	Configure *Configure `json:"configure,omitempty"`
	Resume    *Resume    `json:"resume,omitempty"`
	Reattach  bool       `json:"reattach,omitempty"`
	UsageFrom *int64     `json:"usageFrom,omitempty"`
}

type Resume struct {
	ID       string `json:"id,omitempty"`
	Received uint64 `json:"received"`
}

type Response struct {
	OK        bool                `json:"ok"`
	Error     string              `json:"error,omitempty"`
	Version   string              `json:"version,omitempty"`
	Stats     *Stats              `json:"stats,omitempty"`
	Session   string              `json:"session,omitempty"`
	Received  uint64              `json:"received,omitempty"`
	Listening []api.ListeningPort `json:"listening,omitempty"`
	Streams   *int                `json:"streams,omitempty"`
	Handover  bool                `json:"handover,omitempty"`
}

type Exec struct {
	Cmd   []string          `json:"cmd,omitempty"`
	Shell string            `json:"shell,omitempty"`
	Env   map[string]string `json:"env,omitempty"`
	Cwd   string            `json:"cwd,omitempty"`
	User  string            `json:"user,omitempty"`
	TTY   bool              `json:"tty,omitempty"`
	Rows  int               `json:"rows,omitempty"`
	Cols  int               `json:"cols,omitempty"`
	Term  string            `json:"term,omitempty"`
}

type File struct {
	Path      string `json:"path"`
	Mode      uint32 `json:"mode"`
	Owner     string `json:"owner,omitempty"`
	Content   []byte `json:"content"`
	Remove    bool   `json:"remove,omitempty"`
	MergeJSON bool   `json:"mergeJson,omitempty"`
}

type Configure struct {
	Env      map[string]string `json:"env,omitempty"`
	Files    []File            `json:"files,omitempty"`
	Commands []string          `json:"commands,omitempty"`
}

type Stats struct {
	Uptime      float64       `json:"uptime"`
	Load1       float64       `json:"load1"`
	MemTotalMB  int           `json:"memTotalMB"`
	MemUsedMB   int           `json:"memUsedMB"`
	DiskTotalGB float64       `json:"diskTotalGB"`
	DiskUsedGB  float64       `json:"diskUsedGB"`
	Desktop     bool          `json:"desktop"`
	CPU         *float64      `json:"cpu,omitempty"`
	Usage       []UsageSample `json:"usage,omitempty"`
}

type UsageSample struct {
	Time      int64   `json:"t"`
	CPU       float64 `json:"cpu"`
	MemUsedMB int     `json:"memUsedMB"`
}

type FrameType byte

const (
	FrameStdin FrameType = iota
	FrameStdout
	FrameStderr
	FrameResize
	FrameExit
	FrameSignal
	FrameCloseStdin
)

type Resize struct {
	Rows int `json:"rows"`
	Cols int `json:"cols"`
}

type ExitStatus struct {
	Code  int    `json:"code"`
	Error string `json:"error,omitempty"`
}

const maxFrame = 4 << 20

func WriteJSONLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

func ReadJSONLine(r *bufio.Reader, v any) error {
	line, err := r.ReadBytes('\n')
	if err != nil {
		if len(line) == 0 {
			return err
		}
	}
	if len(line) > 1<<24 {
		return errors.New("line too long")
	}
	return json.Unmarshal(line, v)
}

type FrameWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func NewFrameWriter(w io.Writer) *FrameWriter {
	return &FrameWriter{w: w}
}

func (f *FrameWriter) Write(t FrameType, payload []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var hdr [5]byte
	hdr[0] = byte(t)
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(payload)))
	if _, err := f.w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) == 0 {
		return nil
	}
	_, err := f.w.Write(payload)
	return err
}

func (f *FrameWriter) WriteJSON(t FrameType, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return f.Write(t, b)
}

func ReadFrame(r io.Reader) (FrameType, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(hdr[1:])
	if n > maxFrame {
		return 0, nil, fmt.Errorf("frame too large: %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, nil, err
	}
	return FrameType(hdr[0]), buf, nil
}

type StreamWriter struct {
	F    *FrameWriter
	Type FrameType
}

func (s StreamWriter) Write(p []byte) (int, error) {
	for off := 0; off < len(p); off += 32 << 10 {
		end := off + 32<<10
		if end > len(p) {
			end = len(p)
		}
		if err := s.F.Write(s.Type, p[off:end]); err != nil {
			return off, err
		}
	}
	return len(p), nil
}
