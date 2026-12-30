package jira

import "testing"

// @tên trên Jira là một nhãn riêng: chữ thường phải cách chữ ngay sau, không dính "@Req Sentinelhaha".
func TestADFTextSpacesAfterMention(t *testing.T) {
	doc := `{"type":"doc","version":1,"content":[{"type":"bulletList","content":[{"type":"listItem","content":[
		{"type":"paragraph","content":[{"type":"mention","attrs":{"id":"a1","text":"@Req Sentinel"}},{"type":"text","text":"hahaha"}]}]}]},
		{"type":"paragraph","content":[{"type":"mention","attrs":{"id":"a2","text":"@An"}},{"type":"text","text":" xem giúp"}]}]}`
	if got := adfText([]byte(doc)); got != "@Req Sentinel hahaha\n@An xem giúp" {
		t.Fatalf("adfText = %q", got)
	}
}
