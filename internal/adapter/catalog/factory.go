// Package catalog wires a playlist to the Provider that can read it.
package catalog

import (
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/RafaelFernandesBR/ondatv/internal/adapter/m3u"
	"github.com/RafaelFernandesBR/ondatv/internal/adapter/xtream"
	"github.com/RafaelFernandesBR/ondatv/internal/domain"
)

// Factory implements domain.ProviderFactory.
type Factory struct {
	Client  *http.Client
	DataDir string
}

var _ domain.ProviderFactory = Factory{}

func (f Factory) New(p domain.Playlist) (domain.Provider, error) {
	switch p.Kind {
	case domain.KindM3U:
		return m3u.NewProvider(p, f.Client, filepath.Join(f.DataDir, "cache")), nil
	case domain.KindXtream:
		return xtream.NewProvider(p, f.Client), nil
	}
	return nil, fmt.Errorf("%w: unknown playlist kind %q", domain.ErrInvalid, p.Kind)
}
