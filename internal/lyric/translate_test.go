package lyric

import (
	"strings"
	"testing"
)

func TestNeedsTranslation(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    bool
	}{
		{"chinese", "[00:01.00]窗外的麻雀 在电线杆上多嘴\n[00:02.00]你说这一句 很有夏天的感觉\n[00:03.00]手中的铅笔 在纸上来来回回", false},
		{"english", "[00:01.00]We're no strangers to love\n[00:02.00]You know the rules and so do I\n[00:03.00]A full commitment's what I'm thinking of", true},
		{"japanese", "[00:01.00]君の名前を呼んだ あの日の空は青くて\n[00:02.00]ずっと忘れないから 何度も思い出すよ\n[00:03.00]風が吹くたびに 君を探している", true},
		{"korean", "[00:01.00]너의 이름을 불렀어 그날의 하늘은 푸르렀지\n[00:02.00]영원히 잊지 않을게 매일 너를 생각해\n[00:03.00]바람이 불 때마다 너를 찾고 있어", true},
		{"chinese with english chorus", "我们的故事 像一首歌\n那些年 我们一起走过\nYeah we were young and free\n我们的故事 还在继续\n那些回忆 都在心里", false},
		{"credits only", "[00:00.000] 作词 : 周杰伦\n[00:01.000] 作曲 : 周杰伦", false},
		{"plain english", "Hello darkness my old friend\nI've come to talk with you again\nBecause a vision softly creeping", true},
		{"chinese with pinyin", "[00:21.21]看窗外的世界 繁华喧闹的夜\n[00:21.21]kàn chuāng wài de shì jiè   fán huá xuān nào de yè\n" +
			"[00:26.01]孤单身影随风在空中摇摇坠跌\n[00:26.01]gū dān shēn yǐng suí fēng zài kōng zhōng yáo yáo zhuì diē\n" +
			"[00:30.78]秋风萧瑟凛冽 满天飞舞风雪\n[00:30.78]qiū fēng xiāo sè lǐn liè   mǎn tiān fēi wǔ fēng xuě", false},
	}
	for _, tc := range cases {
		if got := NeedsTranslation(tc.content); got != tc.want {
			t.Errorf("%s: NeedsTranslation = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLooksBilingual(t *testing.T) {
	merged := strings.Join([]string{
		"[00:01.00]We're no strangers to love",
		"[00:01.00]我们都很熟悉爱",
		"[00:05.00]You know the rules and so do I",
		"[00:05.00]你知道规则 我也一样",
		"[00:09.00]Never gonna give you up",
		"[00:09.00]永远不会放弃你",
		"[00:13.00]Never gonna let you down",
		"[00:13.00]永远不会让你失望",
	}, "\n") + "\n"
	if !LooksBilingual(merged) {
		t.Error("merged output should be recognised as bilingual")
	}

	plain := "Hello darkness my old friend\n你好 黑暗 我的老朋友\nI've come to talk with you again\n我又来和你交谈\nBecause a vision softly creeping\n因为一个幻影悄悄爬行\n"
	if !LooksBilingual(plain) {
		t.Error("plain bilingual text should be recognised")
	}

	englishOnly := "[00:01.00]We're no strangers to love\n[00:02.00]You know the rules and so do I\n[00:03.00]A full commitment's what I'm thinking of\n"
	if LooksBilingual(englishOnly) {
		t.Error("single-language text must not look bilingual")
	}

	chineseOnly := "[00:01.00]窗外的麻雀\n[00:02.00]在电线杆上多嘴\n[00:03.00]你说这一句\n"
	if LooksBilingual(chineseOnly) {
		t.Error("Chinese-only text must not look bilingual")
	}

	pinyin := strings.Join([]string{
		"[00:21.21]看窗外的世界 繁华喧闹的夜",
		"[00:21.21]kàn chuāng wài de shì jiè   fán huá xuān nào de yè",
		"[00:26.01]孤单身影随风在空中摇摇坠跌",
		"[00:26.01]gū dān shēn yǐng suí fēng zài kōng zhōng yáo yáo zhuì diē",
		"[00:30.78]秋风萧瑟凛冽 满天飞舞风雪",
		"[00:30.78]qiū fēng xiāo sè lǐn liè   mǎn tiān fēi wǔ fēng xuě",
		"[00:35.61]因为你的出现打破所有的一切",
		"[00:35.61]yīn wéi nǐ de chū xiàn dǎ pò suǒ yǒu de yī qiē",
	}, "\n") + "\n"
	if LooksBilingual(pinyin) {
		t.Error("Chinese with pinyin gloss must not look bilingual")
	}

	untonedPinyin := "[00:01.00]看窗外的世界 繁华喧闹的夜\n[00:01.00]kan chuang wai de shi jie fan hua xuan nao de ye\n" +
		"[00:02.00]孤单身影随风在空中摇摇坠跌\n[00:02.00]gu dan shen ying sui feng zai kong zhong yao yao zhui die\n" +
		"[00:03.00]秋风萧瑟凛冽 满天飞舞风雪\n[00:03.00]qiu feng xiao se lin lie man tian fei wu feng xue\n"
	if LooksBilingual(untonedPinyin) {
		t.Error("Chinese with untoned pinyin gloss must not look bilingual")
	}
}

func TestIsRomanizedChinese(t *testing.T) {
	yes := []string{
		"kàn chuāng wài de shì jiè   fán huá xuān nào de yè",
		"cuò jué",
		"LAI YU FU ZI MEI",
		"gu dan shen ying sui feng zai kong zhong yao yao zhui die",
		"lǚ xíng",
		"Hello darkness my old friend",
		"We're no strangers to love",
		"Never gonna give you up",
	}
	for i, line := range yes {
		want := i < 5
		if got := isRomanizedChinese(line); got != want {
			t.Errorf("isRomanizedChinese(%q) = %v, want %v", line, got, want)
		}
	}
}

func TestMergeBilingual(t *testing.T) {
	content := "[ti:Song]\n[00:10.00][01:00.00]chorus line\n[00:20.00]second line\n\n[00:30.00]third line\n"
	got := MergeBilingual(content, []string{"副歌", "", "第三行"})
	want := "[ti:Song]\n" +
		"[00:10.00][01:00.00]chorus line\n" +
		"[00:10.00][01:00.00] 副歌\n" +
		"[00:20.00]second line\n" +
		"\n" +
		"[00:30.00]third line\n" +
		"[00:30.00] 第三行\n"
	if got != want {
		t.Fatalf("MergeBilingual =\n%q\nwant\n%q", got, want)
	}
}

func TestMergeBilingualPreservesSpeakerLabels(t *testing.T) {
	content := "[00:10.00][Singer A]Hello world\n[00:20.00][Chorus]Goodbye my friend\n"
	got := MergeBilingual(content, []string{"[Singer A]你好世界", "再见我的朋友"})
	want := "[00:10.00][Singer A]Hello world\n" +
		"[00:10.00] [Singer A]你好世界\n" +
		"[00:20.00][Chorus]Goodbye my friend\n" +
		"[00:20.00] [Chorus]再见我的朋友\n"
	if got != want {
		t.Fatalf("MergeBilingual =\n%q\nwant\n%q", got, want)
	}
}

func TestLooksBilingualIgnoresSpeakerLabels(t *testing.T) {
	content := "[00:01.00][Singer A]Hello there\n[00:01.00][Singer A]你好\n" +
		"[00:05.00][Singer B]Another line tonight\n[00:05.00][Singer B]另一句\n" +
		"[00:09.00][Chorus]Sing with me\n[00:09.00][Chorus]和我一起唱\n"
	if !LooksBilingual(content) {
		t.Fatal("labeled bilingual lyric not detected")
	}
	main, translation, synced := SplitLayers(content)
	if !synced || len(main) != 3 || len(translation) != 3 || main[0].Value != "[Singer A]Hello there" {
		t.Fatalf("layers main=%+v translation=%+v synced=%v", main, translation, synced)
	}
}

func TestTranslatableLines(t *testing.T) {
	content := "[ti:x]\n[ar:y]\n[00:01.00]a\n[00:02.00][00:03.00]b\n\n[00:04.00]\n[00:05.00]c\n"
	got := translatableLines(content)
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("lines = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestTranslationState(t *testing.T) {
	chinese := "[00:01.00]我们吻别在无人的街,让风痴笑我不能拒绝\n"
	foreign := "[00:01.00]We kissed goodbye on a lonely street tonight\n[00:05.00]and the wind laughed at me again\n"
	bilingual := "[00:01.00]We kissed goodbye on a lonely street\n[00:01.00]我们吻别在无人的街\n" +
		"[00:05.00]and the wind laughed at me again\n[00:05.00]风又一次嘲笑我\n" +
		"[00:09.00]nothing left to say tonight\n[00:09.00]今夜已无话可说\n"
	cases := []struct {
		name     string
		content  string
		decided  bool
		expected string
	}{
		{"chinese", chinese, false, "none"},
		{"foreign pending", foreign, false, "pending"},
		{"foreign decided", foreign, true, "none"},
		{"bilingual", bilingual, true, "translated"},
	}
	for _, tc := range cases {
		if got := translationState(tc.content, tc.decided); got != tc.expected {
			t.Errorf("%s: translationState = %q, want %q", tc.name, got, tc.expected)
		}
	}
}
