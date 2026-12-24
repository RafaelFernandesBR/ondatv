package dlna

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

const (
	avTransportURN      = "urn:schemas-upnp-org:service:AVTransport:1"
	renderingControlURN = "urn:schemas-upnp-org:service:RenderingControl:1"
)

// Play loads streamURL onto the TV via SetAVTransportURI and starts playback.
func (c *Client) Play(ctx context.Context, tv domain.TV, streamURL, title, mimeType string) error {
	if mimeType == "" {
		mimeType = "video/mp4"
	}
	didl := buildDIDLLite(streamURL, title, mimeType)
	body := fmt.Sprintf(
		"<InstanceID>0</InstanceID><CurrentURI>%s</CurrentURI><CurrentURIMetaData>%s</CurrentURIMetaData>",
		escapeXML(streamURL), escapeXML(didl),
	)
	if _, err := c.soap(ctx, tv.AVTransportURL, avTransportURN, "SetAVTransportURI", body); err != nil {
		return fmt.Errorf("%w: set tv stream: %w", domain.ErrUpstream, err)
	}
	if _, err := c.soap(ctx, tv.AVTransportURL, avTransportURN, "Play", "<InstanceID>0</InstanceID><Speed>1</Speed>"); err != nil {
		// Some TVs (notably Samsung Tizen when switching channels) automatically
		// enter TRANSITIONING/PLAYING right after SetAVTransportURI and answer Play
		// with UPnP 701 ("Transition not available") even though playback started.
		if strings.Contains(err.Error(), "UPnP 701") {
			if raw, serr := c.soap(ctx, tv.AVTransportURL, avTransportURN, "GetTransportInfo", "<InstanceID>0</InstanceID>"); serr == nil {
				st := extractTag(raw, "CurrentTransportState")
				if st == "PLAYING" || st == "TRANSITIONING" {
					c.log.Debug("dlna Play returned 701 while already active", "tv", tv.Name, "state", st)
					return nil
				}
			}
		}
		return fmt.Errorf("%w: start tv playback: %w", domain.ErrUpstream, err)
	}
	return nil
}

// Pause pauses current playback on the TV.
func (c *Client) Pause(ctx context.Context, tv domain.TV) error {
	if _, err := c.soap(ctx, tv.AVTransportURL, avTransportURN, "Pause", "<InstanceID>0</InstanceID>"); err != nil {
		return fmt.Errorf("%w: pause tv: %w", domain.ErrUpstream, err)
	}
	return nil
}

// Resume resumes paused playback on the TV.
func (c *Client) Resume(ctx context.Context, tv domain.TV) error {
	if _, err := c.soap(ctx, tv.AVTransportURL, avTransportURN, "Play", "<InstanceID>0</InstanceID><Speed>1</Speed>"); err != nil {
		return fmt.Errorf("%w: resume tv: %w", domain.ErrUpstream, err)
	}
	return nil
}

// Stop stops playback on the TV.
func (c *Client) Stop(ctx context.Context, tv domain.TV) error {
	if _, err := c.soap(ctx, tv.AVTransportURL, avTransportURN, "Stop", "<InstanceID>0</InstanceID>"); err != nil {
		return fmt.Errorf("%w: stop tv: %w", domain.ErrUpstream, err)
	}
	return nil
}

// Status reads playback state and (when supported) volume and mute state from the TV.
func (c *Client) Status(ctx context.Context, tv domain.TV) (domain.TVStatus, error) {
	raw, err := c.soap(ctx, tv.AVTransportURL, avTransportURN, "GetTransportInfo", "<InstanceID>0</InstanceID>")
	if err != nil {
		return domain.TVStatus{}, fmt.Errorf("%w: tv status: %w", domain.ErrUpstream, err)
	}
	st := domain.TVStatus{
		State: extractTag(raw, "CurrentTransportState"),
	}
	if tv.RenderingControlURL != "" {
		if volRaw, err := c.soap(ctx, tv.RenderingControlURL, renderingControlURN, "GetVolume", "<InstanceID>0</InstanceID><Channel>Master</Channel>"); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(extractTag(volRaw, "CurrentVolume"))); err == nil {
				st.Volume = n
			}
		} else {
			c.log.Debug("dlna GetVolume failed", "tv", tv.Name, "err", err)
		}
		if muteRaw, err := c.soap(ctx, tv.RenderingControlURL, renderingControlURN, "GetMute", "<InstanceID>0</InstanceID><Channel>Master</Channel>"); err == nil {
			v := strings.ToLower(strings.TrimSpace(extractTag(muteRaw, "CurrentMute")))
			st.Muted = v == "1" || v == "true"
		} else {
			c.log.Debug("dlna GetMute failed", "tv", tv.Name, "err", err)
		}
	}
	return st, nil
}

// SetVolume sets the Master volume (0-100) on the TV.
func (c *Client) SetVolume(ctx context.Context, tv domain.TV, volume int) error {
	if tv.RenderingControlURL == "" {
		return fmt.Errorf("%w: tv does not expose volume control", domain.ErrInvalid)
	}
	volume = min(max(volume, 0), 100)
	body := fmt.Sprintf("<InstanceID>0</InstanceID><Channel>Master</Channel><DesiredVolume>%d</DesiredVolume>", volume)
	if _, err := c.soap(ctx, tv.RenderingControlURL, renderingControlURN, "SetVolume", body); err != nil {
		return fmt.Errorf("%w: set tv volume: %w", domain.ErrUpstream, err)
	}
	return nil
}

// SetMute toggles mute on the TV.
func (c *Client) SetMute(ctx context.Context, tv domain.TV, muted bool) error {
	if tv.RenderingControlURL == "" {
		return fmt.Errorf("%w: tv does not expose mute control", domain.ErrInvalid)
	}
	val := 0
	if muted {
		val = 1
	}
	body := fmt.Sprintf("<InstanceID>0</InstanceID><Channel>Master</Channel><DesiredMute>%d</DesiredMute>", val)
	if _, err := c.soap(ctx, tv.RenderingControlURL, renderingControlURN, "SetMute", body); err != nil {
		return fmt.Errorf("%w: set tv mute: %w", domain.ErrUpstream, err)
	}
	return nil
}

func (c *Client) soap(ctx context.Context, endpoint, serviceURN, action, innerXML string) (string, error) {
	envelope := fmt.Sprintf(
		`<?xml version="1.0" encoding="utf-8"?>`+
			`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">`+
			`<s:Body><u:%s xmlns:u="%s">%s</u:%s></s:Body></s:Envelope>`,
		action, serviceURN, innerXML, action,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(envelope))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPACTION", fmt.Sprintf(`"%s#%s"`, serviceURN, action))

	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxXMLBytes))
	if err != nil {
		return "", err
	}
	body := string(data)
	if resp.StatusCode >= http.StatusBadRequest {
		code := extractTag(body, "errorCode")
		desc := extractTag(body, "errorDescription")
		if code != "" || desc != "" {
			return "", fmt.Errorf("HTTP %d (UPnP %s %s)", resp.StatusCode, code, desc)
		}
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return body, nil
}

func buildDIDLLite(streamURL, title, mimeType string) string {
	if strings.TrimSpace(title) == "" {
		title = "IPTV Web"
	}
	flags := "DLNA.ORG_OP=01;DLNA.ORG_FLAGS=01700000000000000000000000000000"
	switch mimeType {
	case "application/vnd.apple.mpegurl":
		flags = "*"
	case "video/vnd.dlna.mpeg-tts":
		flags = "DLNA.ORG_OP=00;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=01700000000000000000000000000000"
	}
	proto := fmt.Sprintf("http-get:*:%s:%s", mimeType, flags)
	return fmt.Sprintf(
		`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/">`+
			`<item id="1" parentID="0" restricted="1"><dc:title>%s</dc:title><upnp:class>object.item.videoItem</upnp:class>`+
			`<res protocolInfo="%s">%s</res></item></DIDL-Lite>`,
		escapeXML(title), escapeXML(proto), escapeXML(streamURL),
	)
}

// xmlReplacer uses named entities (&quot;, &apos;) rather than Go's xml.EscapeText
// numeric entities (&#34;, &#39;), which Samsung Tizen UPnP rejects with error 402.
var xmlReplacer = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"'", "&apos;",
)

func escapeXML(s string) string {
	return xmlReplacer.Replace(s)
}

// extractTag reads the text inside the first matching XML element by local name.
func extractTag(raw, localName string) string {
	dec := xml.NewDecoder(strings.NewReader(raw))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == localName {
			var text string
			if err := dec.DecodeElement(&text, &se); err == nil {
				return text
			}
			return ""
		}
	}
}
