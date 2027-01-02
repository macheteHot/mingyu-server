package textutil

import "testing"

func TestLooksMojibake(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"chinese", "周杰伦 - 七里香", false},
		{"english", "Never Gonna Give You Up", false},
		{"portuguese", "São Paulo", false},
		{"swedish", "Björk", false},
		{"replacement", "������", true},
		{"utf8 as latin1", "Ã©tÃ©", true},
		{"gbk as latin1", "ä¸­æ–‡", true},
		{"gbk garbage", "锟斤拷锟斤拷", true},
		{"invalid utf8", string([]byte{0xD6, 0xDC, 0xBD, 0xDC}), true},
		{"question marks only", "????", true},
		{"question marks prefix", "?Hi-Res?????", true},
		{"legitimate question", "Help, Lord! Wilt Thou quite destroy us?", false},
		{"single question", "Why?", false},
	}
	for _, tc := range cases {
		if got := LooksMojibake(tc.in); got != tc.want {
			t.Errorf("%s: LooksMojibake(%q) = %v, want %v", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestDecodeLegacyText(t *testing.T) {
	// GBK for 周杰伦 and 凤凰传奇.
	zhou := []byte{0xD6, 0xDC, 0xBD, 0xDC, 0xC2, 0xD7}
	if got, ok := DecodeLegacyText(zhou); !ok || got != "周杰伦" {
		t.Fatalf("DecodeLegacyText(GBK) = %q, %v", got, ok)
	}
	if got := CleanText(string(zhou)); got != "周杰伦" {
		t.Fatalf("CleanText(GBK) = %q", got)
	}
	if got := CleanText("周杰伦"); got != "周杰伦" {
		t.Fatalf("CleanText(UTF-8) = %q", got)
	}
}

func TestLooksCorruptedLyric(t *testing.T) {
	good := "[00:01.00]你与我要是\uFFFD上 会引发一串爆炸\n[00:02.00]我知我与你 会爱得激烈\n"
	if LooksCorruptedLyric(good) {
		t.Fatal("one stray replacement character rejected a readable LRC")
	}
	if got := StripReplacement(good); got != "[00:01.00]你与我要是上 会引发一串爆炸\n[00:02.00]我知我与你 会爱得激烈\n" {
		t.Fatalf("StripReplacement = %q", got)
	}
	if !LooksCorruptedLyric("\uFFFD\uFFFD\uFFFD\uFFFD\n") {
		t.Fatal("fully broken text was accepted")
	}
	if !LooksCorruptedLyric("[00:01.00]ä¸­æ–‡\n[00:02.00]正常歌词\n") {
		t.Fatal("mojibake marker was accepted")
	}
}
