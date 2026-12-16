package worker

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"
)

const sparseMagic = "ENTSPRS1"

const maxSparseExtents = 1 << 22

type extent struct{ off, n int64 }

type sparseFile struct {
	f       *os.File
	size    int64
	extents []extent
}

func openSparse(path string) (*sparseFile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	extents, err := dataExtents(f, st.Size())
	if err != nil {
		f.Close()
		return nil, err
	}
	return &sparseFile{f: f, size: st.Size(), extents: extents}, nil
}

func dataExtents(f *os.File, size int64) ([]extent, error) {
	fd := int(f.Fd())
	var out []extent
	for off := int64(0); off < size; {
		start, err := unix.Seek(fd, off, unix.SEEK_DATA)
		if errors.Is(err, unix.ENXIO) {
			break
		}
		if err != nil {
			return []extent{{0, size}}, nil
		}
		end, err := unix.Seek(fd, start, unix.SEEK_HOLE)
		if err != nil {
			end = size
		}
		end = min(end, size)
		out = append(out, extent{start, end - start})
		off = end
	}
	if len(out) > maxSparseExtents {
		return []extent{{0, size}}, nil
	}
	return out, nil
}

func (s *sparseFile) Close() error { return s.f.Close() }

func (s *sparseFile) encodedSize() int64 {
	n := int64(len(sparseMagic)) + 16 + 16*int64(len(s.extents))
	for _, e := range s.extents {
		n += e.n
	}
	return n
}

func (s *sparseFile) WriteTo(w io.Writer) (int64, error) {
	head := make([]byte, 0, len(sparseMagic)+16+16*len(s.extents))
	head = append(head, sparseMagic...)
	head = binary.BigEndian.AppendUint64(head, uint64(s.size))
	head = binary.BigEndian.AppendUint64(head, uint64(len(s.extents)))
	for _, e := range s.extents {
		head = binary.BigEndian.AppendUint64(head, uint64(e.off))
		head = binary.BigEndian.AppendUint64(head, uint64(e.n))
	}
	written, err := w.Write(head)
	total := int64(written)
	if err != nil {
		return total, err
	}
	for _, e := range s.extents {
		n, err := io.Copy(w, io.NewSectionReader(s.f, e.off, e.n))
		total += n
		if err != nil {
			return total, err
		}
		if n != e.n {
			return total, fmt.Errorf("%s changed while it was being sent", s.f.Name())
		}
	}
	return total, nil
}

func receiveSparse(path string, r io.Reader, room func(int64) error) (string, error) {
	head := make([]byte, len(sparseMagic)+16)
	if _, err := io.ReadFull(r, head); err != nil {
		return "", err
	}
	if string(head[:len(sparseMagic)]) != sparseMagic {
		return "", errors.New("not a sparse stream")
	}
	size := int64(binary.BigEndian.Uint64(head[8:]))
	count := binary.BigEndian.Uint64(head[16:])
	if size < 0 || count > maxSparseExtents {
		return "", errors.New("sparse stream header is out of range")
	}
	table := make([]byte, 16*count)
	if _, err := io.ReadFull(r, table); err != nil {
		return "", err
	}
	extents := make([]extent, count)
	var next, data int64
	for i := range extents {
		e := extent{int64(binary.BigEndian.Uint64(table[16*i:])), int64(binary.BigEndian.Uint64(table[16*i+8:]))}
		if e.off < next || e.n <= 0 || e.off > size || e.n > size-e.off {
			return "", errors.New("sparse stream extents are out of order or out of range")
		}
		extents[i], next, data = e, e.off+e.n, data+e.n
	}
	if room != nil {
		if err := room(data); err != nil {
			return "", err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := f.Truncate(size); err != nil {
		return "", err
	}
	sum := sha256.New()
	var at int64
	for _, e := range extents {
		if err := hashZeros(sum, e.off-at); err != nil {
			return "", err
		}
		if _, err := io.Copy(io.NewOffsetWriter(f, e.off), io.TeeReader(io.LimitReader(r, e.n), sum)); err != nil {
			return "", err
		}
		at = e.off + e.n
	}
	if err := hashZeros(sum, size-at); err != nil {
		return "", err
	}
	if fi, err := f.Stat(); err != nil || fi.Size() != size {
		return "", errors.New("the sparse stream ended early")
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), f.Close()
}

var zeroBlock = make([]byte, 1<<20)

func hashZeros(w io.Writer, n int64) error {
	for n > 0 {
		k := min(n, int64(len(zeroBlock)))
		if _, err := w.Write(zeroBlock[:k]); err != nil {
			return err
		}
		n -= k
	}
	return nil
}

func contentHash(path string) (string, error) {
	s, err := openSparse(path)
	if err != nil {
		return "", err
	}
	defer s.Close()
	sum := sha256.New()
	var at int64
	for _, e := range s.extents {
		if err := hashZeros(sum, e.off-at); err != nil {
			return "", err
		}
		if _, err := io.Copy(sum, io.NewSectionReader(s.f, e.off, e.n)); err != nil {
			return "", err
		}
		at = e.off + e.n
	}
	if err := hashZeros(sum, s.size-at); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}
