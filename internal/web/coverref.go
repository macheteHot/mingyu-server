package web

import "github.com/macheteHot/mingyu-server/internal/libraryfs"

// coverRef versions a cover id with the cached file's content hash for the
// legacy Web/admin payloads. User-facing v1 routes use the apiv1 equivalent.
func (s *Server) coverRef(id string) string {
	return libraryfs.VersionedCoverID(libraryfs.CoversDir(s.cfg.AppDataPath()), id)
}
