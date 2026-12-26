package lyric

import "testing"

func TestNormalizeAndNegotiateLanguage(t *testing.T) {
	cases := map[string]string{
		"zh":         LangZhHans,
		"zh-CN":      LangZhHans,
		"zh-Hans":    LangZhHans,
		"zh-TW":      LangZhHant,
		"zh-HK":      LangZhHant,
		"en-US":      LangEnglish,
		"ja_JP":      LangJapanese,
		"ko":         LangKorean,
		"fr":         "fr",
		"xx-unknown": "",
		"":           "",
		"und":        "",
	}
	for in, want := range cases {
		if got := NormalizeLanguage(in); got != want {
			t.Errorf("NormalizeLanguage(%q) = %q, want %q", in, got, want)
		}
	}
	if !SameLanguage("zh-CN", "zh-Hans") || SameLanguage("zh-Hans", "zh-Hant") || SameLanguage("en", "ja") {
		t.Fatal("SameLanguage mismatch")
	}
	neg := map[string]string{
		"":                        LangZhHans,
		"zh-CN,zh;q=0.9,en;q=0.8": LangZhHans,
		"en-US,en;q=0.9,zh;q=0.8": LangEnglish,
		"ja-JP,en;q=0.5":          LangJapanese,
		"fr-FR":                   "fr",
		"de;q=0,en;q=0.4":         LangEnglish,
		"xx;q=1,zh-TW;q=0.5":      LangZhHant,
	}
	for header, want := range neg {
		if got := NegotiateLanguage(header, LangZhHans); got != want {
			t.Errorf("NegotiateLanguage(%q) = %q, want %q", header, got, want)
		}
	}
}

func TestDetectLanguageAndAlignTranslation(t *testing.T) {
	if got := DetectLanguage("[00:01.00]We're no strangers to love\n[00:02.00]You know the rules and so do I\n"); got != LangEnglish {
		t.Fatalf("english detect = %q", got)
	}
	if got := DetectLanguage("[00:01.00]窗外的麻雀在电线杆上多嘴\n"); got != LangZhHans {
		t.Fatalf("chinese detect = %q", got)
	}
	if got := DetectLanguage("[00:01.00]君のことが好きです\n"); got != LangJapanese {
		t.Fatalf("japanese detect = %q", got)
	}
	source := "[00:01.00]Hello world\n[00:02.00]Hello again\n"
	got := AlignTranslationContent(source, []string{"你好世界", ""})
	want := "[00:01.00] 你好世界\n"
	if got != want {
		t.Fatalf("AlignTranslationContent = %q, want %q", got, want)
	}
}
