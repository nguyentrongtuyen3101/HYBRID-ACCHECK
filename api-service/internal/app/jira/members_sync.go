package jira

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"reqsentinel/api/internal/domain"
)

// ---------- Đồng bộ thành viên hai chiều ----------
//
// Vai trò ReqSentinel ↔ vai trò project Jira: owner ↔ Administrators, editor ↔ Member (Developers),
// viewer ↔ Viewer (Users; site không có vai trò này thì dùng vai trò của editor). Chỉ xét người đã kết nối Jira
// (mới biết tài khoản Jira nào là người dùng nào); nhóm và vai trò khác trên Jira không đụng tới.
//
// Thao tác trên ReqSentinel (đổi vai trò, xoá, nhận lời mời) được làm ngay trên Jira bằng tài khoản Jira của người
// thao tác. Worker định kỳ so ba phía cho từng tài khoản: vai trò Jira hiện tại, vai trò ReqSentinel, và vai trò đã
// khớp lần trước (jira_member_snapshot) — bên nào khác lần trước là bên vừa đổi và được chép sang bên kia. Thay đổi
// từ Jira đi qua đúng luật của ReqSentinel (không gỡ được người tạo project, không mất owner cuối); bị luật chặn thì
// Jira được trả về như cũ.

// MemberApplier ghi thay đổi thành viên làm trên Jira vào project ReqSentinel (hiện thực: projects.Service).
type MemberApplier interface {
	// ApplyJiraMembership đặt vai trò của userID trong project (nil = rời project), theo luật của ReqSentinel.
	ApplyJiraMembership(ctx context.Context, projectID, userID string, role *domain.ProjectRole) error
}

// SetMemberApplier nối nơi nhận thay đổi thành viên từ Jira (gọi ở composition root).
func (s *Service) SetMemberApplier(m MemberApplier) { s.members = m }

// roleOfName: vai trò ReqSentinel tương ứng tên vai trò Jira ("" = không đồng bộ vai trò này).
func roleOfName(name string) domain.ProjectRole {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "administrators", "administrator", "admin", "admins":
		return domain.ProjectOwner
	// Jira Cloud hiện trả vai trò "Member" của project company-managed dưới tên nội bộ atlassian-member-role
	case "member", "members", "developers", "developer", "atlassian-member-role":
		return domain.ProjectEditor
	case "viewer", "viewers", "users", "user", "atlassian-viewer-role":
		return domain.ProjectViewer
	}
	return ""
}

var roleRank = map[domain.ProjectRole]int{domain.ProjectViewer: 1, domain.ProjectEditor: 2, domain.ProjectOwner: 3}

// roleMap: các vai trò Jira của một project, đã phân loại.
type roleMap struct {
	roles  []domain.JiraRole             // chỉ các vai trò đồng bộ
	kind   map[string]domain.ProjectRole // role id → vai trò ReqSentinel
	target map[domain.ProjectRole]string // vai trò ReqSentinel → role id dùng khi gán
	of     map[string]string             // account id → role id cao nhất đang có
}

func newRoleMap(all []domain.JiraRole) roleMap {
	m := roleMap{kind: map[string]domain.ProjectRole{}, target: map[domain.ProjectRole]string{}, of: map[string]string{}}
	for _, r := range all {
		k := roleOfName(r.Name)
		if k == "" {
			continue
		}
		m.roles = append(m.roles, r)
		m.kind[r.ID] = k
		if _, ok := m.target[k]; !ok {
			m.target[k] = r.ID
		}
		for _, a := range r.Accounts {
			if cur, ok := m.of[a]; !ok || roleRank[k] > roleRank[m.kind[cur]] {
				m.of[a] = r.ID
			}
		}
	}
	if _, ok := m.target[domain.ProjectViewer]; !ok {
		if id, ok := m.target[domain.ProjectEditor]; ok {
			m.target[domain.ProjectViewer] = id
		}
	}
	return m
}

// want: role id Jira cho vai trò ReqSentinel (nil = không trong project → "").
func (m roleMap) want(r *domain.ProjectRole) string {
	if r == nil {
		return ""
	}
	return m.target[*r]
}

// agrees: vai trò Jira jr và vai trò ReqSentinel r đã khớp nhau.
func (m roleMap) agrees(jr string, r *domain.ProjectRole) bool {
	if r == nil || jr == "" {
		return r == nil && jr == ""
	}
	return jr == m.target[*r] || m.kind[jr] == *r
}

// set đặt tài khoản vào đúng vai trò roleID trên Jira ("" = gỡ khỏi project): thêm trước, gỡ các vai trò khác sau,
// để không lúc nào người đó mất quyền vào project giữa chừng.
func (s *Service) setRole(ctx context.Context, a domain.JiraAuth, key string, m roleMap, account, roleID string) error {
	if roleID != "" {
		i := slices.IndexFunc(m.roles, func(r domain.JiraRole) bool { return r.ID == roleID })
		if i < 0 || !slices.Contains(m.roles[i].Accounts, account) {
			if err := s.d.Client.AddRoleActor(ctx, a, key, roleID, account); err != nil {
				return err
			}
		}
	}
	for _, r := range m.roles {
		if r.ID != roleID && slices.Contains(r.Accounts, account) {
			if err := s.d.Client.RemoveRoleActor(ctx, a, key, r.ID, account); err != nil {
				return err
			}
		}
	}
	return nil
}

var errNoJiraRole = domain.JiraRejected("the Jira project has no Administrators / Member / Viewer role to map to")

// SyncMember làm trên Jira việc vừa đổi thành viên trên ReqSentinel (role nil = rời project), bằng tài khoản Jira
// của byUserID. nil: không có gì để đồng bộ (chưa cấu hình, project chưa gắn Jira).
func (s *Service) SyncMember(ctx context.Context, byUserID string, p domain.Project, userID string, role *domain.ProjectRole) *domain.JiraSync {
	if !s.Enabled() || p.JiraProjectKey == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	l, err := s.d.Links.Get(ctx, userID)
	switch {
	case domain.IsNotFound(err):
		return &domain.JiraSync{Status: domain.JiraSkipped, Reason: "jira_member_not_connected"}
	case err != nil:
		return s.result(ctx, err)
	}
	key := *p.JiraProjectKey
	roleID, err := call(ctx, s, s.adminOr(ctx, byUserID), func(a domain.JiraAuth) (string, error) {
		roles, err := s.d.Client.ProjectRoles(ctx, a, key)
		if err != nil {
			return "", err
		}
		m := newRoleMap(roles)
		want := m.want(role)
		if role != nil && want == "" {
			return "", errNoJiraRole
		}
		return want, s.setRole(ctx, a, key, m, l.AccountID, want)
	})
	if err == nil {
		if err := s.d.Links.SetMemberSnapshot(ctx, p.ID, l.AccountID, roleID); err != nil {
			s.d.Log.WarnContext(ctx, "store jira member snapshot failed", "project_id", p.ID, "err", err)
		}
	}
	return s.result(ctx, err)
}

// PullMembers đồng bộ thành viên của mọi project đang gắn Jira (worker gọi theo chu kỳ).
func (s *Service) PullMembers(ctx context.Context) error {
	if !s.Enabled() || s.members == nil {
		return nil
	}
	projects, err := s.d.Projects.ListJiraLinked(ctx)
	if err != nil {
		return err
	}
	for _, p := range projects {
		admin := s.adminOr(ctx, s.writer(ctx, p, ""))
		s.silenceProject(ctx, admin, *p.JiraProjectKey) // project gắn từ trước: tắt email Jira
		s.ensureWorkflow(ctx, admin, *p.JiraProjectKey) // và cài 7 trạng thái
		if err := s.syncMembers(ctx, p); err != nil && ctx.Err() == nil {
			s.d.Log.WarnContext(ctx, "jira member sync failed", "project_id", p.ID, "err", err)
		}
	}
	return nil
}

// rsMember: thành viên ReqSentinel đã kết nối Jira.
type rsMember struct {
	userID string
	role   domain.ProjectRole
}

func (s *Service) syncMembers(ctx context.Context, p domain.Project) error {
	key := *p.JiraProjectKey
	members, err := s.d.Members.List(ctx, p.ID)
	if err != nil {
		return err
	}
	// Đọc / sửa vai trò Jira bằng tài khoản của owner (người tạo trước): việc này cần quyền quản trị project Jira.
	owners := []string{}
	if sys := s.systemUser(ctx); sys != "" { // tài khoản hệ thống là quản trị Jira: luôn sửa được vai trò
		owners = append(owners, sys)
	}
	if p.OwnerID != nil {
		owners = append(owners, *p.OwnerID)
	}
	rs := map[string]rsMember{} // account id → thành viên
	for _, mb := range members {
		if !mb.JiraConnected {
			continue
		}
		l, err := s.d.Links.Get(ctx, mb.UserID)
		if domain.IsNotFound(err) {
			continue
		}
		if err != nil {
			return err
		}
		rs[l.AccountID] = rsMember{userID: mb.UserID, role: mb.Role}
		if mb.Role == domain.ProjectOwner && !slices.Contains(owners, mb.UserID) {
			owners = append(owners, mb.UserID)
		}
	}
	var by string
	var roles []domain.JiraRole
	for _, uid := range owners {
		roles, err = call(ctx, s, uid, func(a domain.JiraAuth) ([]domain.JiraRole, error) {
			return s.d.Client.ProjectRoles(ctx, a, key)
		})
		if err == nil {
			by = uid
			break
		}
	}
	if by == "" {
		return nil // không owner nào đã kết nối và có quyền quản trị project Jira
	}
	m := newRoleMap(roles)
	snap, err := s.d.Links.MemberSnapshot(ctx, p.ID)
	if err != nil {
		return err
	}
	accounts := map[string]bool{}
	for a := range rs {
		accounts[a] = true
	}
	for a := range m.of {
		accounts[a] = true
	}
	for a := range snap {
		accounts[a] = true
	}
	sysAccount := s.systemAccount(ctx)
	for _, account := range slices.Sorted(maps.Keys(accounts)) {
		if account == sysAccount { // tài khoản hệ thống không phải thành viên dự án nào
			continue
		}
		if err := s.syncAccount(ctx, p, by, m, rs, snap[account], account); err != nil {
			if ctx.Err() != nil {
				return err
			}
			s.d.Log.WarnContext(ctx, "jira member sync failed", "project_id", p.ID, "err", err)
		}
	}
	return nil
}

// syncAccount so ba phía cho một tài khoản Jira và chép thay đổi sang bên còn lại.
func (s *Service) syncAccount(ctx context.Context, p domain.Project, by string, m roleMap, rs map[string]rsMember,
	snap, account string) error {
	jr := m.of[account]
	mb, isMember := rs[account]
	userID := mb.userID
	var role *domain.ProjectRole
	if isMember {
		role = &mb.role
	} else {
		l, err := s.d.Links.GetByAccount(ctx, account)
		if domain.IsNotFound(err) {
			return nil // tài khoản Jira chưa gắn với người dùng ReqSentinel nào
		}
		if err != nil {
			return err
		}
		userID = l.UserID
	}
	push := func(roleID string) error {
		if role != nil && roleID == "" {
			return errNoJiraRole
		}
		if err := do(ctx, s, by, func(a domain.JiraAuth) error {
			return s.setRole(ctx, a, *p.JiraProjectKey, m, account, roleID)
		}); err != nil {
			return err
		}
		return s.d.Links.SetMemberSnapshot(ctx, p.ID, account, roleID)
	}
	switch {
	case m.agrees(jr, role):
		if jr != snap {
			return s.d.Links.SetMemberSnapshot(ctx, p.ID, account, jr)
		}
		return nil
	case snap == "" && jr != "" && role != nil:
		// Lần đầu thấy người này ở cả hai bên với vai trò khác nhau: vai trò trên ReqSentinel được giữ.
		return push(m.want(role))
	case jr != snap:
		// Jira vừa đổi: ghi vào ReqSentinel theo luật của ReqSentinel.
		var next *domain.ProjectRole
		if jr != "" {
			k := m.kind[jr]
			next = &k
		}
		err := s.members.ApplyJiraMembership(ctx, p.ID, userID, next)
		var de *domain.Error
		switch {
		case err == nil:
			return s.d.Links.SetMemberSnapshot(ctx, p.ID, account, jr)
		case errors.As(err, &de) && role != nil:
			// Bị luật chặn (người tạo project, owner cuối): trả Jira về như trên ReqSentinel.
			return push(m.want(role))
		case errors.As(err, &de):
			s.d.Log.DebugContext(ctx, "jira member not added", "project_id", p.ID, "reason", de.Code)
			return nil
		}
		return err
	default:
		// ReqSentinel đã đổi mà Jira chưa theo (lần đẩy ngay lúc thao tác thất bại): đẩy lại.
		return push(m.want(role))
	}
}
