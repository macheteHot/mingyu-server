package lyric

import "testing"

func TestCreditLinesFilteredFromLyrics(t *testing.T) {
	lrc := "[ti:歌名]\n[00:00.00]歌手：某人\n[00:01.00]作词 : 张三\n[00:02.00]曲：李四\n[00:03.00]第一句歌词\n[00:04.00]编曲: 王五\n[00:05.00]第二句歌词\n"
	var got []string
	for _, ln := range Lines(lrc) {
		got = append(got, ln.Value)
	}
	if len(got) != 2 || got[0] != "第一句歌词" || got[1] != "第二句歌词" {
		t.Fatalf("lines = %q", got)
	}
	plain := "歌手：某人\n曲: 李四\n{\"t\":-1,\"c\":[{\"tx\":\"作词: \"},{\"tx\":\"张三\"}]}\n[00:00.00-1] 作曲 : 王五\n第一句\n第二句\n"
	if texts := plainLines(plain); len(texts) != 2 || texts[0] != "第一句" || texts[1] != "第二句" {
		t.Fatalf("plain lines = %q", texts)
	}
}

func TestNoiseWatermarkLinesFiltered(t *testing.T) {
	content := "[00:00.00]www.xxxmusic.com\n[00:01.00]第一句\n[00:02.00]更多歌词访问 www.xxx.com\n[00:03.00]第二句\n[00:04.00]QQ群：123456789\n[00:05.00]微信号：music888\n[00:06.00]第三句\n[00:07.00]https://example.com/lyrics\n"
	var got []string
	for _, ln := range Lines(content) {
		got = append(got, ln.Value)
	}
	if len(got) != 3 || got[0] != "第一句" || got[1] != "第二句" || got[2] != "第三句" {
		t.Fatalf("lines = %q", got)
	}
	plain := "www.xxxmusic.com\n第一句\n第二句\n"
	if texts := plainLines(plain); len(texts) != 2 || texts[0] != "第一句" || texts[1] != "第二句" {
		t.Fatalf("plain lines = %q", texts)
	}
}

func TestTrackHeaderLine(t *testing.T) {
	title := "光年之外 (电影《太空旅客》主题曲)"
	artist := "G.E.M.邓紫棋"
	header := "光年之外 (《太空旅客（Passengers）》电影中国区主题曲) - G.E.M. 邓紫棋"
	if !IsTrackHeaderLine(header, title, artist) {
		t.Fatalf("header not detected: %q", header)
	}
	if IsTrackHeaderLine("感受停在我发端的指尖", title, artist) {
		t.Fatal("normal lyric misdetected as header")
	}
}
