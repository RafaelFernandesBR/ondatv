// Package m3u parses M3U playlists and serves them as a domain.Provider.
package m3u

import (
	"bufio"
	"io"
	"regexp"
	"strconv"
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
	u := strings.ToLower(e.URL)
	switch {
	case strings.Contains(u, "/movie/"):
		return domain.Movie
	case strings.Contains(u, "/series/"):
		return domain.Series
	default:
		return domain.Live
	}
}

type parsedSeries struct {
	SeriesName   string
	Season       int
	Episode      int
	EpisodeTitle string
	Matched      bool
}

var (
	reSeriesSE = regexp.MustCompile(`(?i)(?:^|[\s\-–—|:_.\[\(])((?:S|T)(\d{1,3})\s*E(\d{1,4}))(?:$|[\s\-–—|:_.\]\)])`)
	reSeriesX  = regexp.MustCompile(`(?i)(?:^|[\s\-–—|:_.\[\(])((\d{1,2})x(\d{2,4}))(?:$|[\s\-–—|:_.\]\)])`)
)

// parseSeriesEntry extracts series name, season number, episode number and episode title
// from an M3U entry name such as "The Rainmaker S02E03" or "Show - T01E05 - Piloto".
func parseSeriesEntry(name, group string) parsedSeries {
	raw := strings.TrimSpace(name)
	for _, re := range []*regexp.Regexp{reSeriesSE, reSeriesX} {
		m := re.FindStringSubmatchIndex(raw)
		if m == nil {
			continue
		}
		season, errS := strconv.Atoi(raw[m[4]:m[5]])
		episode, errE := strconv.Atoi(raw[m[6]:m[7]])
		if errS != nil || errE != nil {
			continue
		}
		prefix := trimSeriesPrefix(raw[:m[2]])
		suffix := trimSeriesSuffix(raw[m[3]:])
		if prefix == "" {
			if g := strings.TrimSpace(group); g != "" {
				prefix = g
			} else {
				prefix = raw
			}
		}
		epTitle := suffix
		if epTitle == "" {
			epTitle = raw
		}
		return parsedSeries{
			SeriesName:   prefix,
			Season:       season,
			Episode:      episode,
			EpisodeTitle: epTitle,
			Matched:      true,
		}
	}
	fallback := raw
	if fallback == "" {
		fallback = groupLabel(group)
	}
	return parsedSeries{
		SeriesName:   fallback,
		Season:       1,
		Episode:      1,
		EpisodeTitle: fallback,
		Matched:      false,
	}
}

func trimSeriesPrefix(s string) string {
	return strings.TrimSpace(strings.TrimRight(s, " \t-–—|:_.[("))
}

func trimSeriesSuffix(s string) string {
	return strings.TrimSpace(strings.TrimLeft(s, " \t-–—|:_.)]"))
}
