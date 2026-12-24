package streamproxy

import (
	"net/url"
	"regexp"
	"strings"
)

var uriAttr = regexp.MustCompile(`URI="([^"]*)"`)

// RewritePlaylist makes every reference inside an HLS playlist (segments,
// variant playlists, keys, init maps, renditions) point back to the proxy.
// base is the final URL of the playlist (after redirects), used to resolve
// relative references. seal maps an absolute upstream URL to a proxy path.
func RewritePlaylist(body string, base *url.URL, seal func(string) string) string {
	resolve := func(ref string) string {
		u, err := base.Parse(strings.TrimSpace(ref))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return ref
		}
		return seal(u.String())
	}
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
		case strings.HasPrefix(trimmed, "#"):
			lines[i] = uriAttr.ReplaceAllStringFunc(line, func(m string) string {
				ref := uriAttr.FindStringSubmatch(m)[1]
				return `URI="` + resolve(ref) + `"`
			})
		default:
			lines[i] = resolve(trimmed)
		}
	}
	return strings.Join(lines, "\n")
}
