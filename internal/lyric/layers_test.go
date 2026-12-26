package lyric

import "testing"

func TestSplitLayersTimed(t *testing.T) {
	content := "[00:01.00]We're no strangers to love\n" +
		"[00:01.00]我们是很久以前就相识的陌生人\n" +
		"[00:05.00]You know the rules and so do I\n" +
		"[00:05.00]你知道规则 我也明白\n"
	main, translation, synced := SplitLayers(content)
	if !synced {
		t.Fatal("expected synced layers")
	}
	if len(main) != 2 || len(translation) != 2 {
		t.Fatalf("main=%d translation=%d", len(main), len(translation))
	}
	if main[0].Start != 1000 || main[0].Value != "We're no strangers to love" {
		t.Fatalf("main[0] = %+v", main[0])
	}
	if translation[0].Start != 1000 || translation[0].Value != "我们是很久以前就相识的陌生人" {
		t.Fatalf("translation[0] = %+v", translation[0])
	}
}

// Two genuine lines at the same timestamp must stay in the main layer.
func TestSplitLayersKeepsSameScriptLines(t *testing.T) {
	content := "[00:01.00]First voice\n[00:01.00]Second voice\n"
	main, translation, synced := SplitLayers(content)
	if !synced || len(main) != 2 || translation != nil {
		t.Fatalf("main=%+v translation=%+v synced=%v", main, translation, synced)
	}
}

func TestSplitLayersKanjiOnlyJapanesePair(t *testing.T) {
	content := "[00:53.09] 一富士 二鷹 三茄子!\n" +
		"[00:53.09] 一富士 二鹰 三茄子！\n" +
		"[00:56.52] Everybody あっぱれ ゲン担ぎ!\n" +
		"[00:56.52] 大家 干得漂亮 讨个好彩头！\n"
	main, translation, synced := SplitLayers(content)
	if !synced || len(main) != 2 || len(translation) != 2 {
		t.Fatalf("main=%+v translation=%+v synced=%v", main, translation, synced)
	}
	if main[0].Start != 53090 || main[0].Value != "一富士 二鷹 三茄子!" {
		t.Fatalf("main[0] = %+v", main[0])
	}
	if translation[0].Start != 53090 || translation[0].Value != "一富士 二鹰 三茄子！" {
		t.Fatalf("translation[0] = %+v", translation[0])
	}
	if main[1].Start != 56520 || translation[1].Start != 56520 {
		t.Fatalf("second pair misaligned: main=%+v translation=%+v", main[1], translation[1])
	}
}

func TestSplitLayersPlain(t *testing.T) {
	content := "We're no strangers to love\n我们是很久以前就相识的陌生人\nYou know the rules and so do I\n你知道规则 我也明白\n"
	main, translation, synced := SplitLayers(content)
	if synced {
		t.Fatal("plain lyrics must not be synced")
	}
	if len(main) != 2 || len(translation) != 2 {
		t.Fatalf("main=%+v translation=%+v", main, translation)
	}
	if main[0].Value != "We're no strangers to love" || translation[1].Value != "你知道规则 我也明白" {
		t.Fatalf("layers = %+v / %+v", main, translation)
	}
}

func TestSplitLayersChineseOnly(t *testing.T) {
	content := "[00:01.00]窗外的麻雀\n[00:02.00]在电线杆上多嘴\n"
	main, translation, synced := SplitLayers(content)
	if !synced || len(main) != 2 || translation != nil {
		t.Fatalf("main=%+v translation=%+v", main, translation)
	}
}

func TestSplitLayersKeepsPinyinInMain(t *testing.T) {
	content := "[00:21.21]看窗外的世界 繁华喧闹的夜\n" +
		"[00:21.21]kàn chuāng wài de shì jiè   fán huá xuān nào de yè\n" +
		"[00:26.01]孤单身影随风在空中摇摇坠跌\n" +
		"[00:26.01]gū dān shēn yǐng suí fēng zài kōng zhōng yáo yáo zhuì diē\n"
	main, translation, synced := SplitLayers(content)
	if !synced || len(main) != 4 || translation != nil {
		t.Fatalf("main=%+v translation=%+v synced=%v", main, translation, synced)
	}
	if got := MainLyrics(content); got != content {
		t.Fatalf("MainLyrics changed pinyin lyrics:\n%q", got)
	}
}

func TestMainLyricsStripsTranslations(t *testing.T) {
	content := "[ti:Song]\n[00:01.00]Line one\n[00:01.00]第一行\n[00:02.00]Line two\n[00:02.00]第二行\n"
	got := MainLyrics(content)
	want := "[ti:Song]\n[00:01.00]Line one\n[00:02.00]Line two\n"
	if got != want {
		t.Fatalf("MainLyrics =\n%q\nwant\n%q", got, want)
	}
}

func TestMainLyricsKeepsSingleLayer(t *testing.T) {
	content := "[00:01.00]窗外的麻雀\n[00:02.00]在电线杆上多嘴\n"
	if got := MainLyrics(content); got != content {
		t.Fatalf("MainLyrics changed a single layer:\n%q", got)
	}
}
