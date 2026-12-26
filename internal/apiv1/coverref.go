package apiv1

import "github.com/macheteHot/mingyu-server/internal/libraryfs"

// coverArtRef returns a cover id with the cached file's content hash appended
// so clients cache cover images by version and only refetch after replacement.
func (s *Server) coverArtRef(id string) string {
	return libraryfs.VersionedCoverID(s.coversDir, id)
}
