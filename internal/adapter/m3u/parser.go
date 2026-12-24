// Package m3u parses M3U playlists and serves them as a domain.Provider.
package m3u

import (
	"bufio"
	"io"
	"regexp"
	"strings"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

// Entry is one #EXTINF record plus its URL.
type Entry struct {
	Name  string
	URL   string
	Logo  string
	Group string
}

var attrRe = regexp.MustCompile(`([A-Za-z0-9_-]+)="([^"]*)"`)

// Parse streams entries to fn without loading the whole list in memory.
// fn returns false to stop early.
func Parse(r io.Reader, fn func(Entry) bool) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var cur *Entry
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXTINF:"):
			e := parseInfo(line)
			cur = &e
		case strings.HasPrefix(line, "#"):
		default:
			if cur == nil {
				continue
			}
			cur.URL = line
			if !fn(*cur) {
				return nil
			}
			cur = nil
		}
	}
	return sc.Err()
}

func parseInfo(line string) Entry {
	var e Entry
	for _, m := range attrRe.FindAllStringSubmatch(line, -1) {
		switch strings.ToLower(m[1]) {
		case "tvg-logo":
			e.Logo = m[2]
		case "group-title":
			e.Group = m[2]
		}
	}
	// The display name is whatever follows the last comma outside quotes.
	rest := attrRe.ReplaceAllString(line, "")
	if i := strings.LastIndexByte(rest, ','); i >= 0 {
		e.Name = strings.TrimSpace(rest[i+1:])
	}
	return e
}

// Classify guesses the content kind from the stream URL.
func Classify(e Entry) domain.ContentKind {
	switch {
	case strings.Contains(e.URL, "/movie/"):
		return domain.Movie
	case strings.Contains(e.URL, "/series/"):
		return domain.Series
	default:
		return domain.Live
	}
}
