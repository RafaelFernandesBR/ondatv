package storage

import (
	"context"
	"errors"
	"testing"

	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

func TestTVStoreRoundTrip(t *testing.T) {
	s, err := NewTVStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	list, err := s.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("initial List = %v, %v", list, err)
	}

	tv := domain.TV{
		ID:                  "tv1",
		Name:                "Quarto 1 tv",
		Host:                "192.168.1.12",
		Location:            "http://192.168.1.12:9197/dmr",
		AVTransportURL:      "http://192.168.1.12:9197/upnp/control/AVTransport1",
		RenderingControlURL: "http://192.168.1.12:9197/upnp/control/RenderingControl1",
		Model:               "QN43QEF1AGXZD",
	}
	if err := s.Save(ctx, tv); err != nil {
		t.Fatal(err)
	}

	got, err := s.Get(ctx, "tv1")
	if err != nil || got != tv {
		t.Fatalf("Get = %+v, %v", got, err)
	}

	tv.Name = "Sala TV"
	if err := s.Save(ctx, tv); err != nil {
		t.Fatal(err)
	}
	list, err = s.List(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "Sala TV" {
		t.Fatalf("updated List = %+v, %v", list, err)
	}

	if err := s.Delete(ctx, "tv1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "tv1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if err := s.Delete(ctx, "tv1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}
}
