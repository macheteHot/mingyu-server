package store

import (
	"database/sql"
	"path/filepath"
	"slices"
	"testing"
)

func TestFTSSearch(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "fts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &Store{db: db}
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	exec(schema)
	exec(`insert into library(id,name,root_path) values(1,'Music','/music');
		insert into artist(id,name,alias) values('ar','周杰倫','周杰伦');
		insert into artist_profile(artist_id,aliases) values('ar','Jay Chou');
		insert into album(id,name,alias,artist_id,song_count) values('al','葉惠美','叶惠美','ar',1);
		insert into track(id,library_id,title,alias,artist_id,album_id,locked) values
		('a',1,'夜曲 Moonlight','夜曲月光曲','ar','al',1), ('b',1,'Moon','','','',1);`)
	exec(`insert into track(id,library_id,title,locked) values('c',1,'Moon "OR" 星星星',1);
		insert into track(id,library_id,title,missing,file_path,locked) values('d',1,'Moon',1,'gone',1);`)
	check := func(q string, limit, offset int, want ...string) {
		t.Helper()
		_, _, songs, err := s.SearchPage(t.Context(), q, 0, 0, limit, offset)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		if got := trackIDs(songs); !slices.Equal(got, want) {
			t.Fatalf("%q: got %v, want %v", q, got, want)
		}
	}
	check("mOOn", 10, 0, "b", "a", "c")
	check("moon", 1, 1, "a")
	for _, q := range []string{"月光曲", "夜曲 Jay", "周杰伦 Moon", "叶惠美", "葉惠美", "M_onl%", "月_曲", "曲"} {
		check(q, 10, 0, "a")
	}
	check(`"OR"`, 10, 0, "c")
	check("星星星", 10, 0, "c")
	check("Jay 星星星", 10, 0)
	exec(`delete from track where id='b'; vacuum;
		update track set rowid=12345 where id='a';
		update track set title='Sunrise',alias='日出时分' where id='a';`)
	check("moon", 10, 0, "c")
	check("月光曲", 10, 0)
	check("Sunrise", 10, 0, "a")
	check("日出时", 10, 0, "a")
	exec(`update track set alias='黎明时分' where id='a';
		insert into track(id,library_id,title,locked) values('b',1,'Other',1);`)
	check("日出时", 10, 0)
	check("黎明时", 10, 0, "a")
	check("moon", 10, 0, "c")
	check("Other", 10, 0, "b")
}
