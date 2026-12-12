package browsercookies

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/anforsm/bat.dev/internal/api"
)

const macEpochOffset = 978307200

func safariSources(home string) []Source {
	library := filepath.Join(home, "Library", "Containers", "com.apple.Safari", "Data", "Library")
	var out []Source
	for _, path := range []string{
		filepath.Join(library, "Cookies", "Cookies.binarycookies"),
		filepath.Join(home, "Library", "Cookies", "Cookies.binarycookies"),
	} {
		if found, blocked := probe(path); found {
			out = append(out, Source{Browser: "Safari", Path: path, Blocked: blocked, kind: safari})
			break
		}
	}
	stores, _ := filepath.Glob(filepath.Join(library, "WebKit", "WebsiteDataStore", "*", "Cookies", "Cookies.binarycookies"))
	if len(stores) == 0 {
		return out
	}
	names := safariProfileNames(filepath.Join(library, "Safari", "SafariTabs.db"))
	for i, path := range stores {
		found, blocked := probe(path)
		if !found {
			continue
		}
		id := filepath.Base(filepath.Dir(filepath.Dir(path)))
		profile := names[strings.ToUpper(id)]
		if profile == "" {
			profile = fmt.Sprintf("profile %d", i+2)
		}
		out = append(out, Source{Browser: "Safari", Profile: profile, Path: path, Blocked: blocked, kind: safari})
	}
	return out
}

func probe(path string) (found, blocked bool) {
	f, err := openFile(path)
	if err == nil {
		f.Close()
		return true, false
	}
	if errors.Is(err, os.ErrPermission) {
		return true, true
	}
	return false, false
}

func safariProfileNames(tabsDB string) map[string]string {
	names := map[string]string{}
	db, done, err := openSnapshot(tabsDB)
	if err != nil {
		return names
	}
	defer done()
	rows, err := db.Query(`SELECT external_uuid, title FROM bookmarks WHERE subtype = 2 AND external_uuid IS NOT NULL AND title IS NOT NULL`)
	if err != nil {
		return names
	}
	defer rows.Close()
	for rows.Next() {
		var id, title string
		if rows.Scan(&id, &title) == nil && id != "" && title != "" {
			names[strings.ToUpper(id)] = title
		}
	}
	return names
}

func readSafari(path string, domains []string) ([]api.BrowserCookie, error) {
	f, err := openFile(path)
	if errors.Is(err, os.ErrPermission) {
		return nil, ErrNeedsFullDiskAccess
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(f)
	if errors.Is(err, os.ErrPermission) {
		return nil, ErrNeedsFullDiskAccess
	}
	if err != nil {
		return nil, err
	}
	return ParseBinaryCookies(raw, domains)
}

func ParseBinaryCookies(raw []byte, domains []string) ([]api.BrowserCookie, error) {
	if len(raw) < 8 || string(raw[:4]) != "cook" {
		return nil, errors.New("not a Safari cookies file")
	}
	pages := int(binary.BigEndian.Uint32(raw[4:8]))
	if 8+4*pages > len(raw) {
		return nil, errors.New("truncated Safari cookies file")
	}
	offset := 8 + 4*pages
	var out []api.BrowserCookie
	for i := range pages {
		size := int(binary.BigEndian.Uint32(raw[8+4*i:]))
		if offset+size > len(raw) {
			return nil, errors.New("truncated Safari cookies page")
		}
		cookies, err := parseCookiePage(raw[offset:offset+size], domains)
		if err != nil {
			return nil, err
		}
		out = append(out, cookies...)
		offset += size
	}
	return out, nil
}

func parseCookiePage(page []byte, domains []string) ([]api.BrowserCookie, error) {
	if len(page) < 8 {
		return nil, errors.New("short Safari cookies page")
	}
	count := int(binary.LittleEndian.Uint32(page[4:8]))
	if 8+4*count > len(page) {
		return nil, errors.New("bad Safari cookies page")
	}
	var out []api.BrowserCookie
	for i := range count {
		start := int(binary.LittleEndian.Uint32(page[8+4*i:]))
		if start+56 > len(page) {
			return nil, errors.New("bad Safari cookie offset")
		}
		size := int(binary.LittleEndian.Uint32(page[start:]))
		if start+size > len(page) {
			return nil, errors.New("bad Safari cookie size")
		}
		rec := page[start : start+size]
		flags := binary.LittleEndian.Uint32(rec[8:])
		field := func(at int) string {
			off := int(binary.LittleEndian.Uint32(rec[at:]))
			if off <= 0 || off >= len(rec) {
				return ""
			}
			end := bytes.IndexByte(rec[off:], 0)
			if end < 0 {
				return ""
			}
			return string(rec[off : off+end])
		}
		domain, name, path, value := field(16), field(20), field(24), field(28)
		if !HostMatches(domain, domains) {
			continue
		}
		expires := math.Float64frombits(binary.LittleEndian.Uint64(rec[40:]))
		c := api.BrowserCookie{Name: name, Value: value, Domain: domain, Path: path, Secure: flags&1 != 0, HTTPOnly: flags&4 != 0, SameSite: "None"}
		if expires > 0 {
			c.Expires = expires + macEpochOffset
		}
		out = append(out, c)
	}
	return out, nil
}
