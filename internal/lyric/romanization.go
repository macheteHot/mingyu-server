package lyric

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// pinyinSyllables is the standard Hanyu Pinyin syllable table (toneless,
// including the ü forms written as v). It lets us recognise a pinyin gloss
// line such as "kàn chuāng wài de shì jiè" so Chinese+拼音 lyrics are not
// mistaken for a bilingual original+translation file.
var pinyinSyllables = func() map[string]bool {
	m := make(map[string]bool)
	for _, s := range strings.Fields(pinyinSyllableList) {
		m[s] = true
	}
	return m
}()

const pinyinSyllableList = `a ai an ang ao
ba bai ban bang bao bei ben beng bi bian biao bie bin bing bo bu
ca cai can cang cao ce cen ceng cha chai chan chang chao che chen cheng chi chong chou chu chua chuai chuan chuang chui chun chuo ci cong cou cu cuan cui cun cuo
da dai dan dang dao de dei den deng di dia dian diao die ding diu dong dou du duan dui dun duo
e ei en eng er
fa fan fang fei fen feng fo fou fu
ga gai gan gang gao ge gei gen geng gong gou gu gua guai guan guang gui gun guo
ha hai han hang hao he hei hen heng hong hou hu hua huai huan huang hui hun huo
ji jia jian jiang jiao jie jin jing jiong jiu ju juan jue jun
ka kai kan kang kao ke kei ken keng kong kou ku kua kuai kuan kuang kui kun kuo
la lai lan lang lao le lei leng li lia lian liang liao lie lin ling liu lo long lou lu luan lue lun luo lv lve
ma mai man mang mao me mei men meng mi mian miao mie min ming miu mo mou mu
na nai nan nang nao ne nei nen neng ni nian niang niao nie nin ning niu nong nou nu nuan nue nuo nv nve
o ou
pa pai pan pang pao pei pen peng pi pian piao pie pin ping po pou pu
qi qia qian qiang qiao qie qin qing qiong qiu qu quan que qun
ran rang rao re ren reng ri rong rou ru rua ruan rui run ruo
sa sai san sang sao se sen seng sha shai shan shang shao she shei shen sheng shi shou shu shua shuai shuan shuang shui shun shuo si song sou su suan sui sun suo
ta tai tan tang tao te tei teng ti tian tiao tie ting tong tou tu tuan tui tun tuo
wa wai wan wang wei wen weng wo wu
xi xia xian xiang xiao xie xin xing xiong xiu xu xuan xue xun
ya yan yang yao ye yi yin ying yo yong you yu yuan yue yun
za zai zan zang zao ze zei zen zeng zha zhai zhan zhang zhao zhe zhei zhen zheng zhi zhong zhou zhu zhua zhuai zhuan zhuang zhui zhun zhuo zi zong zou zu zuan zui zun zuo
hm hng m n ng`

var pinyinVowel = strings.NewReplacer(
	"ā", "a", "á", "a", "ǎ", "a", "à", "a",
	"ē", "e", "é", "e", "ě", "e", "è", "e",
	"ī", "i", "í", "i", "ǐ", "i", "ì", "i",
	"ō", "o", "ó", "o", "ǒ", "o", "ò", "o",
	"ū", "u", "ú", "u", "ǔ", "u", "ù", "u",
	"ǖ", "v", "ǘ", "v", "ǚ", "v", "ǜ", "v", "ü", "v",
	"ń", "n", "ň", "n", "ǹ", "n", "ḿ", "m",
)

// isRomanizedChinese reports whether text is a pinyin/romanization line:
// Latin words only, every one a valid pinyin syllable. English lines normally
// fail the syllable check (for example "love", "world", "the"), so genuine
// translations still count as a second language.
func isRomanizedChinese(text string) bool {
	if text == "" {
		return false
	}
	lowered := pinyinVowel.Replace(strings.ToLower(norm.NFC.String(text)))
	var tokens []string
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			tokens = append(tokens, b.String())
			b.Reset()
		}
	}
	for _, r := range lowered {
		switch {
		case unicode.Is(unicode.Han, r), unicode.Is(unicode.Hiragana, r),
			unicode.Is(unicode.Katakana, r), unicode.Is(unicode.Hangul, r):
			return false
		case unicode.Is(unicode.Latin, r):
			b.WriteRune(r)
		case unicode.Is(unicode.Mn, r):
			// Combining marks should already be composed by NFC; ignore any left.
		default:
			flush()
		}
	}
	flush()
	if len(tokens) == 0 {
		return false
	}
	for _, tok := range tokens {
		if !pinyinSyllables[tok] {
			return false
		}
	}
	return true
}
