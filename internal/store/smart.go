package store

import "context"

type SmartPlaylist struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Rules string `json:"rules"`
}

func (s *Store) SmartPlaylists(ctx context.Context, uid string) ([]SmartPlaylist, error) {
	rows, err := s.db.QueryContext(ctx, `select id,name,rules from smart_playlist where owner_id=? order by name collate nocase`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SmartPlaylist{}
	for rows.Next() {
		var p SmartPlaylist
		if err := rows.Scan(&p.ID, &p.Name, &p.Rules); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CreateSmartPlaylist(ctx context.Context, uid, name, rules string) error {
	_, err := s.db.ExecContext(ctx, `insert into smart_playlist(id,owner_id,name,rules) values(?,?,?,?)`, NewID(), uid, name, rules)
	return err
}
func (s *Store) DeleteSmartPlaylist(ctx context.Context, uid, id string) error {
	res, err := s.db.ExecContext(ctx, `delete from smart_playlist where owner_id=? and id=?`, uid, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
