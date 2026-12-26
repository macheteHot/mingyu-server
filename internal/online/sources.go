package online

import (
	"context"
	"fmt"
	"time"
)

// SourceByName returns the source whose Def().Name matches origin_type.
func (s *Service) SourceByName(name string) *Chain {
	for _, src := range s.sources {
		if src.Def().Name == name {
			return src
		}
	}
	return nil
}

// PageURL rebuilds the original page URL for a stored origin. It is used to
// link a library row back to its source and for future metadata refreshes.
func (s *Service) PageURL(sourceName, id string) string {
	src := s.SourceByName(sourceName)
	if src == nil || id == "" {
		return ""
	}
	return src.PageURL(id)
}

// EnsureCover downloads the source thumbnail next to destBase so the scanner
// can use it as the album cover.
func (s *Service) EnsureCover(ctx context.Context, sourceName, id, destBase string) error {
	src := s.SourceByName(sourceName)
	if src == nil {
		return fmt.Errorf("unknown source")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return src.FetchThumbnail(ctx, id, destBase)
}

// SourceName maps a virtual id prefix (yt, bili) to the stored origin type.
func (s *Service) SourceName(prefix string) (string, bool) {
	src := s.byPrefix[prefix]
	if src == nil {
		return "", false
	}
	return src.Def().Name, true
}
