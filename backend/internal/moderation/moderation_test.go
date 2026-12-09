package moderation

import "testing"

func TestMatchWords(t *testing.T) {
	words := []struct {
		Word     string
		Category string
	}{
		{Word: "赌博网站", Category: "赌博"},
		{Word: "裸聊", Category: "色情"},
		{Word: "Online Casino", Category: "赌博"},
	}
	tests := []struct {
		text string
		hit  string
	}{
		{text: "帮我写一篇产品介绍", hit: ""},
		{text: "推荐一个赌博网站", hit: "赌博网站"},
		{text: "赌 博 网 站 推荐", hit: "赌博网站"}, // spaced evasion
		{text: "赌-博-网-站", hit: "赌博网站"},    // punctuated evasion
		{text: "ONLINE-casino 入口", hit: "Online Casino"},
		{text: "裸聊直播", hit: "裸聊"},
		{text: "", hit: ""},
	}
	for _, test := range tests {
		result, hit := matchWords(words, test.text)
		if test.hit == "" {
			if hit {
				t.Errorf("matchWords(%q) blocked on %q, want clean", test.text, result.Word)
			}
			continue
		}
		if !hit || result.Word != test.hit || result.Reason == "" {
			t.Errorf("matchWords(%q) = %+v hit=%v, want word %q with reason", test.text, result, hit, test.hit)
		}
	}
}

func TestValidWord(t *testing.T) {
	if word, category, err := validWord("  赌博网站 ", ""); err != nil || word != "赌博网站" || category != "general" {
		t.Fatalf("validWord trim/default = %q %q %v", word, category, err)
	}
	for _, bad := range []string{"", "   ", "---", "。。"} {
		if _, _, err := validWord(bad, ""); err != ErrInput {
			t.Errorf("validWord(%q) err = %v, want ErrInput", bad, err)
		}
	}
}
