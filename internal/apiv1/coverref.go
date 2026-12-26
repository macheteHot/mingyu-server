package apiv1

import "github.com/macheteHot/mingyu-server/internal/libraryfs"

// coverArtRef returns a cover id with the cached file's content hash appended
// so clients cache cover images by version and only refetch after replacement.
func (s *Server) coverArtRef(id string) string {
	return libraryfs.VersionedCoverID(s.coversDir, id)
}

// onlineCoverArtRef returns the versioned core cover id for a virtual online
// track, registering the source/id mapping so the cover endpoint can lazily
// fetch the plugin thumbnail into the core cover cache.
func (s *Server) onlineCoverArtRef(prefix, id string) string {
	if s.online == nil || !s.online.Enabled() {
		return ""
	}
	coverID := s.online.CoverRef(prefix, id)
	if coverID == "" {
		return ""
	}
	return s.coverArtRef(coverID)
}
