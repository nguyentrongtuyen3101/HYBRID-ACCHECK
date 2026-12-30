package jira

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

// ---------- Đồng bộ project hai chiều ----------
//
// ReqSentinel → Jira: tạo project trên ReqSentinel (có chọn "tạo luôn trên Jira") → tạo project Jira bằng tài khoản
// Jira của người tạo (người đó làm lead, cần quyền quản trị Jira) rồi gắn.
// Jira → ReqSentinel: người đã kết nối tạo project trên Jira (làm lead) → lượt đồng bộ sau tạo project ReqSentinel
// cùng tên, người đó làm owner, gắn sẵn với project Jira.
// Mỗi project Jira chỉ được xử lý một lần (jira_projects_seen): gỡ gắn rồi cũng không bị nhập lại. Các project Jira
// có sẵn lúc một người mới kết nối chỉ được đánh dấu, không nhập (tránh đổ cả site Jira vào ReqSentinel).

// ProjectCreator tạo project ReqSentinel cho project mới trên Jira (hiện thực: projects.Service).
type ProjectCreator interface {
	CreateFromJira(ctx context.Context, ownerID, name string, description *string, jiraKey string) (domain.Project, error)
}

// SetProjectCreator nối nơi tạo project khi nhập từ Jira (gọi ở composition root, vì projects cũng cần Service này).
func (s *Service) SetProjectCreator(c ProjectCreator) { s.creator = c }

// maxProjectName: độ dài tối đa tên project Jira.
const maxProjectName = 80

// createAttempts: số lần thử khi key / tên đã có người dùng trên Jira.
const createAttempts = 4

// CreateJiraProject tạo project Jira cho project ReqSentinel p bằng tài khoản Jira của actor rồi gắn vào p.
// Trả key đã gắn ("" nếu không tạo được) và kết quả để báo cho người dùng.
func (s *Service) CreateJiraProject(ctx context.Context, actor domain.Actor, p domain.Project, meta app.RequestMeta) (string, *domain.JiraSync) {
	if !s.Enabled() {
		return "", &domain.JiraSync{Status: domain.JiraSkipped, Reason: "jira_not_configured"}
	}
	ctx, cancel := context.WithTimeout(ctx, syncTimeout)
	defer cancel()
	link, err := s.d.Links.Get(ctx, actor.ID)
	if domain.IsNotFound(err) {
		return "", &domain.JiraSync{Status: domain.JiraSkipped, Reason: domain.ErrJiraNotConnected.Code}
	}
	if err != nil {
		return "", s.result(ctx, err)
	}
	// Tạo project cần quyền quản trị Jira: dùng tài khoản hệ thống nếu có, người tạo vẫn là trưởng project.
	by := s.adminOr(ctx, actor.ID)
	existing, err := call(ctx, s, by, func(a domain.JiraAuth) ([]domain.JiraProject, error) {
		return s.d.Client.Projects(ctx, a)
	})
	if err != nil {
		return "", s.result(ctx, err)
	}
	taken := map[string]bool{}
	names := map[string]bool{}
	for _, jp := range existing {
		taken[jp.Key] = true
		names[strings.ToLower(jp.Name)] = true
	}
	baseName := truncateRunes(p.Name, maxProjectName)
	var created domain.JiraProject
	for range createAttempts {
		key := ProjectKeyFor(p.Name, func(k string) bool { return taken[k] })
		name := baseName
		if names[strings.ToLower(name)] {
			name = truncateRunes(baseName, maxProjectName-len(key)-3) + " (" + key + ")"
		}
		in := domain.JiraNewProject{Key: key, Name: name, LeadAccountID: link.AccountID,
			Description: "ReqSentinel: " + strings.TrimRight(s.d.WebURL, "/") + "/projects/" + p.ID}
		created, err = call(ctx, s, by, func(a domain.JiraAuth) (domain.JiraProject, error) {
			return s.d.Client.CreateProject(ctx, a, in)
		})
		if err == nil {
			break
		}
		// Key / tên trùng với project Jira người này không thấy (hoặc đã vào thùng rác): đổi rồi thử lại.
		msg := rejected(err)
		switch {
		case strings.Contains(msg, "projectKey"):
			taken[key] = true
		case strings.Contains(msg, "projectName"):
			names[strings.ToLower(name)] = true
		default:
			return "", s.result(ctx, err)
		}
	}
	if err != nil {
		return "", s.result(ctx, err)
	}
	if _, err := s.d.Links.ClaimProject(ctx, created.ID); err != nil {
		s.d.Log.WarnContext(ctx, "jira project claim failed", "jira_project", created.Key, "err", err)
	}
	if err := s.d.Projects.SetJiraProject(ctx, p.ID, &created.Key); err != nil {
		return "", s.result(ctx, err)
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.jira_create", "project", p.ID,
		map[string]any{"jira_project_key": created.Key}))
	s.silenceProject(ctx, by, created.Key)
	s.ensureWorkflow(ctx, by, created.Key)
	return created.Key, &domain.JiraSync{Status: domain.JiraSynced}
}

// CreateForProject tạo project Jira mới cho project ReqSentinel đã có (chưa gắn Jira), bằng tài khoản Jira của owner
// đang thao tác, rồi gắn luôn. Thành viên đã kết nối Jira được đưa vào project Jira ở lần đồng bộ thành viên kế tiếp.
func (s *Service) CreateForProject(ctx context.Context, actor domain.Actor, projectID string, meta app.RequestMeta) (string, *domain.JiraSync, error) {
	if !s.Enabled() {
		return "", nil, domain.ErrJiraNotConfigured
	}
	p, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermManageProject)
	if err != nil {
		return "", nil, err
	}
	if p.JiraProjectKey != nil {
		return "", nil, domain.Conflict("jira_project_already_linked", "This project is already linked to a Jira project")
	}
	key, sync := s.CreateJiraProject(ctx, actor, p, meta)
	if key != "" {
		p.JiraProjectKey = &key
		if s.members != nil {
			if err := s.syncMembers(ctx, p); err != nil {
				s.d.Log.WarnContext(ctx, "jira member sync after create failed", "project_id", p.ID, "err", err)
			}
		}
	}
	return key, sync, nil
}

// rejected: thông điệp Jira trả khi từ chối (rỗng nếu lỗi khác).
func rejected(err error) string {
	var de *domain.Error
	if errors.As(err, &de) && de.Code == "jira_rejected" {
		msg, _ := de.Params["message"].(string)
		return msg
	}
	return ""
}

// PullProjects nhập các project mới tạo trên Jira (worker và webhook project_created gọi).
func (s *Service) PullProjects(ctx context.Context) error {
	if !s.Enabled() || s.creator == nil {
		return nil
	}
	links, err := s.d.Links.All(ctx)
	if err != nil {
		return err
	}
	sys := s.systemUser(ctx)
	for _, l := range links {
		if l.UserID == sys { // project do tài khoản hệ thống tạo trên Jira không thuộc về ai trong ReqSentinel
			continue
		}
		if err := s.pullUserProjects(ctx, l); err != nil && ctx.Err() == nil {
			s.d.Log.WarnContext(ctx, "jira project pull failed", "user_id", l.UserID, "err", err)
		}
	}
	return nil
}

// pullUserProjects: các project Jira mà người dùng l làm lead và chưa được xử lý → tạo project ReqSentinel.
func (s *Service) pullUserProjects(ctx context.Context, l domain.JiraLink) error {
	projects, err := call(ctx, s, l.UserID, func(a domain.JiraAuth) ([]domain.JiraProject, error) {
		return s.d.Client.Projects(ctx, a)
	})
	if err != nil {
		return err
	}
	mine := make([]domain.JiraProject, 0, len(projects))
	for _, jp := range projects {
		if jp.ID != "" && jp.LeadAccountID == l.AccountID {
			mine = append(mine, jp)
		}
	}
	if !l.ProjectsBaselined {
		return s.baseline(ctx, l.UserID, mine)
	}
	linked, err := s.d.Projects.LinkedJiraProjects(ctx)
	if err != nil {
		return err
	}
	for _, jp := range mine {
		if linked[jp.Key] {
			continue
		}
		ok, err := s.d.Links.ClaimProject(ctx, jp.ID)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		desc := fmt.Sprintf("Tạo từ project Jira %s: %s", jp.Key, s.ProjectURL(jp.Key))
		p, err := s.creator.CreateFromJira(ctx, l.UserID, jp.Name, &desc, jp.Key)
		if err != nil {
			// Bỏ đánh dấu để lượt sau thử lại.
			if uerr := s.d.Links.UnclaimProject(ctx, jp.ID); uerr != nil {
				s.d.Log.WarnContext(ctx, "jira project unclaim failed", "jira_project", jp.Key, "err", uerr)
			}
			return fmt.Errorf("import jira project %s: %w", jp.Key, err)
		}
		s.d.Log.InfoContext(ctx, "imported jira project", "jira_project", jp.Key, "project_id", p.ID)
	}
	return nil
}

// baseline đánh dấu các project Jira có sẵn của người dùng là đã xử lý (không nhập).
func (s *Service) baseline(ctx context.Context, userID string, projects []domain.JiraProject) error {
	for _, jp := range projects {
		if _, err := s.d.Links.ClaimProject(ctx, jp.ID); err != nil {
			return err
		}
	}
	return s.d.Links.SetProjectsBaselined(ctx, userID)
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > max(n, 0) {
		return string(r[:max(n, 0)])
	}
	return s
}
