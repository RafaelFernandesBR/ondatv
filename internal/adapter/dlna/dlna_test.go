package dlna

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

const sampleSamsungDMR = `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>Quarto 1 tv</friendlyName>
    <modelName>QN43QEF1AGXZD</modelName>
    <UDN>uuid:e3593443-eff7-444e-b388-cfa1e70aeda5</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType>
        <controlURL>/upnp/control/RenderingControl1</controlURL>
      </service>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <controlURL>/upnp/control/AVTransport1</controlURL>
      </service>
    </serviceList>
  </device>
</root>`

func newTestClient(srv *httptest.Server) *Client {
	return &Client{
		http:         srv.Client(),
		log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		allowAnyHost: true,
	}
}

func TestInspectAndSOAPControls(t *testing.T) {
	var actions []string
	var lastURI, lastMeta, lastVol, lastMute string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dmr":
			w.Header().Set("Content-Type", "text/xml")
			_, _ = io.WriteString(w, sampleSamsungDMR)
		case "/upnp/control/AVTransport1":
			act := strings.Trim(r.Header.Get("SOAPACTION"), `"`)
			actions = append(actions, act)
			body, _ := io.ReadAll(r.Body)
			text := string(body)
			switch {
			case strings.HasSuffix(act, "#SetAVTransportURI"):
				if strings.Contains(text, "&#34;") || strings.Contains(text, "&#39;") {
					t.Errorf("SOAP body must use named XML entities (&quot;/&apos;), got numeric entities: %s", text)
				}
				lastURI = extractTag(text, "CurrentURI")
				lastMeta = extractTag(text, "CurrentURIMetaData")
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:SetAVTransportURIResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"/></s:Body></s:Envelope>`)
			case strings.HasSuffix(act, "#GetTransportInfo"):
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetTransportInfoResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"><CurrentTransportState>PLAYING</CurrentTransportState></u:GetTransportInfoResponse></s:Body></s:Envelope>`)
			default:
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`)
			}
		case "/upnp/control/RenderingControl1":
			act := strings.Trim(r.Header.Get("SOAPACTION"), `"`)
			actions = append(actions, act)
			body, _ := io.ReadAll(r.Body)
			text := string(body)
			switch {
			case strings.HasSuffix(act, "#GetVolume"):
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetVolumeResponse xmlns:u="urn:schemas-upnp-org:service:RenderingControl:1"><CurrentVolume>25</CurrentVolume></u:GetVolumeResponse></s:Body></s:Envelope>`)
			case strings.HasSuffix(act, "#GetMute"):
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetMuteResponse xmlns:u="urn:schemas-upnp-org:service:RenderingControl:1"><CurrentMute>1</CurrentMute></u:GetMuteResponse></s:Body></s:Envelope>`)
			case strings.HasSuffix(act, "#SetVolume"):
				lastVol = extractTag(text, "DesiredVolume")
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`)
			case strings.HasSuffix(act, "#SetMute"):
				lastMute = extractTag(text, "DesiredMute")
				_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := newTestClient(srv)
	ctx := context.Background()

	tv, err := c.Inspect(ctx, srv.URL+"/dmr")
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if tv.Name != "Quarto 1 tv" || tv.Model != "QN43QEF1AGXZD" || tv.AVTransportURL != srv.URL+"/upnp/control/AVTransport1" {
		t.Fatalf("unexpected tv: %+v", tv)
	}

	if err := c.Play(ctx, tv, "http://192.168.1.17:8088/stream/abc?x=1&y=2", "AMC 4K & HD", "application/vnd.apple.mpegurl"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if lastURI != "http://192.168.1.17:8088/stream/abc?x=1&y=2" {
		t.Errorf("lastURI = %q", lastURI)
	}
	if !strings.Contains(lastMeta, "application/vnd.apple.mpegurl") || !strings.Contains(lastMeta, "AMC 4K &amp; HD") {
		t.Errorf("unexpected DIDL-Lite: %s", lastMeta)
	}

	st, err := c.Status(ctx, tv)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st != (domain.TVStatus{State: "PLAYING", Volume: 25, Muted: true}) {
		t.Errorf("status = %+v", st)
	}

	if err := c.Pause(ctx, tv); err != nil {
		t.Fatalf("Pause: %v", err)
	}
	if err := c.Resume(ctx, tv); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if err := c.Stop(ctx, tv); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := c.SetVolume(ctx, tv, 130); err != nil {
		t.Fatalf("SetVolume: %v", err)
	}
	if lastVol != "100" {
		t.Errorf("volume clamp = %q, want 100", lastVol)
	}
	if err := c.SetMute(ctx, tv, false); err != nil {
		t.Fatalf("SetMute: %v", err)
	}
	if lastMute != "0" {
		t.Errorf("mute = %q, want 0", lastMute)
	}
}

func TestValidateHostRejectsNonPrivateIPs(t *testing.T) {
	c := New(nil)
	for _, bad := range []string{"127.0.0.1", "8.8.8.8", "169.254.169.254", "example.com"} {
		if err := c.validateHost(bad); err == nil {
			t.Errorf("expected %q to be rejected", bad)
		}
	}
	for _, ok := range []string{"192.168.1.12", "10.0.0.5", "172.16.0.2"} {
		if err := c.validateHost(ok); err != nil {
			t.Errorf("expected %q to be allowed, got %v", ok, err)
		}
	}
}

func TestPlayIgnores701WhenAlreadyTransitioningOrPlaying(t *testing.T) {
	state := "TRANSITIONING"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		act := strings.Trim(r.Header.Get("SOAPACTION"), `"`)
		switch {
		case strings.HasSuffix(act, "#SetAVTransportURI"):
			_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body/></s:Envelope>`)
		case strings.HasSuffix(act, "#Play"):
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><detail><UPnPError><errorCode>701</errorCode><errorDescription>Transition not available</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`)
		case strings.HasSuffix(act, "#GetTransportInfo"):
			_, _ = io.WriteString(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetTransportInfoResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"><CurrentTransportState>`+state+`</CurrentTransportState></u:GetTransportInfoResponse></s:Body></s:Envelope>`)
		}
	}))
	defer srv.Close()

	c := newTestClient(srv)
	tv := domain.TV{Name: "Quarto 1 tv", AVTransportURL: srv.URL + "/avt"}

	if err := c.Play(context.Background(), tv, "http://192.168.1.17:8088/stream/a", "Animal Planet HD", "application/vnd.apple.mpegurl"); err != nil {
		t.Fatalf("expected nil when TV is TRANSITIONING after 701, got %v", err)
	}
	state = "STOPPED"
	if err := c.Play(context.Background(), tv, "http://192.168.1.17:8088/stream/a", "Animal Planet HD", "application/vnd.apple.mpegurl"); err == nil {
		t.Fatal("expected error when TV is STOPPED after 701")
	}
}
