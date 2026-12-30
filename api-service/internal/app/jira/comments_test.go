package jira

import (
	"context"
	"slices"
	"testing"
	"time"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

type memReactions struct {
	rows    []domain.JiraCommentReaction
	parents map[string]string
}

func (m *memReactions) Parents(_ context.Context, _, _ string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range m.parents {
		out[k] = v
	}
	return out, nil
}
func (m *memReactions) SetParent(_ context.Context, _, _, cid, parent string) error {
	if m.parents == nil {
		m.parents = map[string]string{}
	}
	m.parents[cid] = parent
	return nil
}

func (m *memReactions) List(_ context.Context, _, _ string) ([]domain.JiraCommentReaction, error) {
	return m.rows, nil
}
func (m *memReactions) Toggle(_ context.Context, _, _, cid, uid, emoji string) (bool, error) {
	i := slices.IndexFunc(m.rows, func(r domain.JiraCommentReaction) bool {
		return r.CommentID == cid && r.UserID == uid && r.Emoji == emoji
	})
	if i >= 0 {
		m.rows = slices.Delete(m.rows, i, i+1)
		return false, nil
	}
	m.rows = append(m.rows, domain.JiraCommentReaction{CommentID: cid, Emoji: emoji, UserID: uid, UserName: "N " + uid})
	return true, nil
}
func (m *memReactions) DeleteComment(_ context.Context, _, cid string) error {
	m.rows = slices.DeleteFunc(m.rows, func(r domain.JiraCommentReaction) bool { return r.CommentID == cid })
	for k, v := range m.parents {
		if k == cid || v == cid {
			delete(m.parents, k)
		}
	}
	return nil
}

func mentionDoc(accounts ...string) []byte {
	s := `{"type":"doc","version":1,"content":[{"type":"paragraph","content":[{"type":"text","text":"Xem giúp "}`
	for _, a := range accounts {
		s += `,{"type":"mention","attrs":{"id":"` + a + `","text":"@` + a + `"}}`
	}
	return []byte(s + `]}]}`)
}

func TestADFMentions(t *testing.T) {
	got := domain.ADFMentions(mentionDoc("jira-an", "jira-chi", "jira-an"))
	if !slices.Equal(got, []string{"jira-an", "jira-chi"}) {
		t.Fatalf("mentions = %v", got)
	}
}

// Như Jira: người được @nhắc nhận thông báo riêng (không nhận thêm thông báo "bình luận"), người viết không tự báo.
func TestCommentMentionNotifies(t *testing.T) {
	e, ev := consoleEnv(t)
	ctx := context.Background()
	// RS-8 do binh tạo và nhận; chi nhắc binh, an, chính mình và một tài khoản không phải thành viên
	if err := e.s.AddIssueComment(ctx, actor("chi"), "p1", "RS-8", mentionDoc("jira-binh", "jira-an", "jira-chi", "jira-xx"), app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(ev.got) != 1 || ev.got[0].Type != domain.EventJiraTaskMentioned ||
		!slices.Equal(ev.got[0].Recipients, []string{"binh", "an"}) || ev.got[0].Data["summary"] != "Viết tài liệu" {
		t.Fatalf("events = %+v", ev.got)
	}
	// Conflict RS-7: bước kéo bình luận về báo người được nhắc; bình luận chuyển cho conflicts kèm danh sách đó
	// để người được nhắc không nhận thêm thông báo "bình luận mới".
	ev.got = nil
	ap := &fakeApplier{}
	e.s.SetApplier(ap)
	// Jira sau khi thêm: issue vừa cập nhật, đọc lại thấy bình luận mới
	e.client.updated = time.Unix(5000, 0)
	e.client.comments = []domain.JiraComment{{ID: "c9", AuthorAccountID: "jira-an", BodyADF: mentionDoc("jira-chi"), Created: time.Unix(5000, 0)}}
	if err := e.s.AddIssueComment(ctx, actor("an"), "p1", "RS-7", mentionDoc("jira-chi"), app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(ev.got) != 1 || ev.got[0].Type != domain.EventJiraTaskMentioned || !slices.Equal(ev.got[0].Recipients, []string{"chi"}) ||
		ev.got[0].Data["comment"] != "Xem giúp @jira-chi" {
		t.Fatalf("linked events = %+v", ev.got)
	}
	if len(ap.got) != 1 || len(ap.got[0].Comments) != 1 || !slices.Equal(ap.got[0].Comments[0].Mentioned, []string{"chi"}) {
		t.Fatalf("applied = %+v", ap.got)
	}
}

func TestCommentEditDeleteAndReactions(t *testing.T) {
	e, ev := consoleEnv(t)
	ctx := context.Background()
	rx := &memReactions{}
	e.s.d.Reactions = rx
	e.client.comments = []domain.JiraComment{{ID: "10", AuthorAccountID: "jira-an", BodyADF: mentionDoc("jira-binh")}}

	// Sửa: binh đã được nhắc từ trước nên chỉ chi (mới) được báo; bản sao trên conflict RS-7 cũng đổi theo
	if err := e.s.EditIssueComment(ctx, actor("an"), "p1", "RS-7", "10", mentionDoc("jira-binh", "jira-chi"), app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.client.calls, "comment-edit RS-7/10 by jira-an") || len(ev.got) != 1 ||
		!slices.Equal(ev.got[0].Recipients, []string{"chi"}) || !slices.Contains(e.issues.commentIDs, "edit i1/10=Xem giúp @jira-binh @jira-chi") {
		t.Fatalf("calls=%v events=%+v copies=%v", e.client.calls, ev.got, e.issues.commentIDs)
	}
	if err := e.s.EditIssueComment(ctx, actor("an"), "p1", "RS-7", "99", mentionDoc(), app.RequestMeta{}); domain.KindOf(err) != domain.KindNotFound {
		t.Fatalf("missing comment: %v", err)
	}
	if err := e.s.EditIssueComment(ctx, actor("an"), "p1", "RS-7", "1;x", mentionDoc(), app.RequestMeta{}); domain.KindOf(err) != domain.KindNotFound {
		t.Fatalf("bad id: %v", err)
	}

	// Cảm xúc: viewer thả được; bấm lại là bỏ; loại lạ bị từ chối
	rs, err := e.s.ToggleReaction(ctx, actor("chi"), "p1", "RS-7", "10", "👍")
	if err != nil || len(rs) != 1 || rs[0].Emoji != "👍" || len(rs[0].Users) != 1 || rs[0].Users[0].UserID != "chi" {
		t.Fatalf("toggle on: %+v %v", rs, err)
	}
	if _, err := e.s.ToggleReaction(ctx, actor("an"), "p1", "RS-7", "10", "👍"); err != nil {
		t.Fatal(err)
	}
	cs, err := e.s.IssueComments(ctx, actor("binh"), "p1", "RS-7")
	if err != nil || len(cs) != 1 || len(cs[0].Reactions) != 1 || len(cs[0].Reactions[0].Users) != 2 {
		t.Fatalf("comments = %+v %v", cs, err)
	}
	if rs, _ = e.s.ToggleReaction(ctx, actor("chi"), "p1", "RS-7", "10", "👍"); len(rs) != 1 || len(rs[0].Users) != 1 {
		t.Fatalf("toggle off: %+v", rs)
	}
	if _, err := e.s.ToggleReaction(ctx, actor("chi"), "p1", "RS-7", "10", "💩"); domain.KindOf(err) != domain.KindValidation {
		t.Fatalf("bad emoji: %v", err)
	}

	// Xóa: gọi Jira bằng tài khoản người xóa, bỏ cảm xúc và bản sao trên conflict
	if err := e.s.DeleteIssueComment(ctx, actor("an"), "p1", "RS-7", "10", app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.client.calls, "comment-delete RS-7/10 by jira-an") || len(rx.rows) != 0 ||
		!slices.Contains(e.issues.commentIDs, "delete i1/10") {
		t.Fatalf("calls=%v reactions=%v copies=%v", e.client.calls, rx.rows, e.issues.commentIDs)
	}
	if err := e.s.DeleteIssueComment(ctx, actor("an"), "p1", "RS-7", "404", app.RequestMeta{}); domain.KindOf(err) != domain.KindNotFound {
		t.Fatalf("already deleted: %v", err)
	}
	// Issue của project khác
	if err := e.s.DeleteIssueComment(ctx, actor("an"), "p1", "HR-1", "10", app.RequestMeta{}); err != domain.ErrJiraIssueNotFound {
		t.Fatalf("other project: %v", err)
	}
}

func TestMentionableListsConnectedMembers(t *testing.T) {
	e, _ := consoleEnv(t)
	ms, err := e.s.Mentionable(context.Background(), actor("chi"), "p1")
	if err != nil || len(ms) != 3 || ms[0].AccountID != "jira-an" || ms[0].Name != "Name an" {
		t.Fatalf("mentionable = %+v %v", ms, err)
	}
}

// Trả lời dạng cây một cấp như Jira: trả lời một câu trả lời thì gắn vào bình luận gốc; xóa gốc thì trả lời thành gốc.
func TestCommentReplyThread(t *testing.T) {
	e, _ := consoleEnv(t)
	ctx := context.Background()
	rx := &memReactions{}
	e.s.d.Reactions = rx
	e.client.comments = []domain.JiraComment{{ID: "10", AuthorAccountID: "jira-an"}, {ID: "11", AuthorAccountID: "jira-chi"}}
	rx.parents = map[string]string{"11": "10", "12": "99"} // 12 trả lời bình luận đã mất

	// trả lời 11 (là trả lời của 10) → gắn vào 10
	if err := e.s.ReplyIssueComment(ctx, actor("chi"), "p1", "RS-8", "11", mentionDoc(), app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if rx.parents["c9"] != "10" {
		t.Fatalf("parents = %v", rx.parents)
	}
	if err := e.s.ReplyIssueComment(ctx, actor("chi"), "p1", "RS-8", "77", mentionDoc(), app.RequestMeta{}); domain.KindOf(err) != domain.KindNotFound {
		t.Fatalf("missing parent: %v", err)
	}
	if err := e.s.ReplyIssueComment(ctx, actor("chi"), "p1", "RS-8", "1 OR 1", mentionDoc(), app.RequestMeta{}); domain.KindOf(err) != domain.KindNotFound {
		t.Fatalf("bad parent: %v", err)
	}

	e.client.comments = append(e.client.comments, domain.JiraComment{ID: "12"}, domain.JiraComment{ID: "c9"})
	cs, err := e.s.IssueComments(ctx, actor("binh"), "p1", "RS-8")
	if err != nil || cs[0].ParentID != "" || cs[1].ParentID != "10" || cs[2].ParentID != "" || cs[3].ParentID != "10" {
		t.Fatalf("comments = %+v %v", cs, err)
	}
	if err := e.s.DeleteIssueComment(ctx, actor("an"), "p1", "RS-8", "10", app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if rx.parents["11"] != "" || rx.parents["c9"] != "" {
		t.Fatalf("after delete parents = %v", rx.parents)
	}
}

// Admin hệ thống (không là thành viên) được @nhắc thì vẫn được báo; người đã khoá / ngoài project thì không.
// Bình luận trên task báo người theo dõi như Jira: người được giao, người tạo, người từng bình luận.
func TestCommentNotifiesAdminAndWatchers(t *testing.T) {
	e, ev := consoleEnv(t)
	ctx := context.Background()
	e.connect(t, "adm")
	e.connect(t, "off")
	e.links.system = "adm"
	e.client.comments = []domain.JiraComment{{ID: "10", AuthorAccountID: "jira-chi"}, {ID: "11", AuthorAccountID: "jira-off"}}

	// an viết trên RS-8 (binh giao + tạo; chi từng bình luận), nhắc admin và người đã khoá
	if err := e.s.ReplyIssueComment(ctx, actor("an"), "p1", "RS-8", "10", mentionDoc("jira-adm", "jira-off"), app.RequestMeta{}); err != nil {
		t.Fatal(err)
	}
	if len(ev.got) != 2 || ev.got[0].Type != domain.EventJiraTaskMentioned || !slices.Equal(ev.got[0].Recipients, []string{"adm"}) ||
		ev.got[1].Type != domain.EventJiraTaskCommented || !slices.Equal(ev.got[1].Recipients, []string{"binh", "chi"}) {
		t.Fatalf("events = %+v", ev.got)
	}
	// Danh sách gợi ý khi gõ @ có cả admin
	ms, err := e.s.Mentionable(ctx, actor("chi"), "p1")
	if err != nil || !slices.ContainsFunc(ms, func(m domain.JiraMentionable) bool { return m.UserID == "adm" }) ||
		slices.ContainsFunc(ms, func(m domain.JiraMentionable) bool { return m.UserID == "off" }) {
		t.Fatalf("mentionable = %+v %v", ms, err)
	}
}

func TestADFPlainSpacesAfterMention(t *testing.T) {
	doc := `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"mention","attrs":{"text":"@Req Sentinel"}},{"type":"text","text":"hahaha"}]}]}`
	if got := adfPlain([]byte(doc)); got != "@Req Sentinel hahaha" {
		t.Fatalf("adfPlain = %q", got)
	}
}
