package store

import (
	"context"
	"encoding/json"
)

type SearchRef struct{ Source, ID, CacheKey string }
type SearchMetadata struct {
	ID, Title, Artist, Cached string
	Duration                  float64
}

// SearchMetadataFor resolves downloaded songs and cached display names in one
// indexed join. Preserve input positions even for duplicates and cache misses.
func (s *Store) SearchMetadataFor(ctx context.Context, refs []SearchRef) ([]SearchMetadata, error) {
	out := make([]SearchMetadata, len(refs))
	if len(refs) == 0 {
		return out, nil
	}
	data, err := json.Marshal(refs)
	if err != nil {
		return out, err
	}
	query := `select r.key,coalesce(t.id,''),coalesce(t.title,''),coalesce(nullif(t.artist_credit,''),a.name,''),coalesce(t.duration,0),coalesce(c.result,'')
 from json_each(?) r left join track t on t.origin_type<>'' and t.origin_type=json_extract(r.value,'$.Source') and t.origin_id=json_extract(r.value,'$.ID') and t.missing=0 and t.locked=1
 left join artist a on a.id=t.artist_id left join ai_cache c on t.id is null and c.video_id=json_extract(r.value,'$.CacheKey')`
	rows, err := s.db.QueryContext(ctx, query, string(data))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var m SearchMetadata
		if err := rows.Scan(&i, &m.ID, &m.Title, &m.Artist, &m.Duration, &m.Cached); err != nil {
			return out, err
		}
		out[i] = m
	}
	return out, rows.Err()
}
