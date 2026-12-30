// Package projects: project, thành viên và lời mời.
package projects

import (
	"context"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

type Deps struct {
	Projects    app.ProjectRepository
	Members     app.MemberRepository
	Invitations app.InvitationRepository
	Users       app.UserRepository
	Stories     app.StoryRepository
	PM          app.PMRepository
	Issues      app.IssueRepository // bỏ giao conflict khi thành viên rời project / thành viewer
	Auth        app.Authorizer
	Opaque      app.OpaqueTokens
	Events      app.EventPublisher
	Tx          app.TxManager
	Audit       app.AuditLog
	History     app.AuditRepository // đọc nhật ký thao tác của dự án
	Clock       app.Clock
	NewID       app.IDGenerator
	WebURL      string       // link chấp nhận lời mời trong email
	Jira        JiraProjects // nil = không tích hợp Jira
}

// JiraProjects: phần Jira của project (hiện thực: jira.Service).
type JiraProjects interface {
	// CreateJiraProject tạo project Jira bằng tài khoản Jira của actor rồi gắn vào p; trả key đã gắn ("" nếu không).
	CreateJiraProject(ctx context.Context, actor domain.Actor, p domain.Project, meta app.RequestMeta) (string, *domain.JiraSync)
	// Enabled: máy chủ đã cấu hình Jira; IsConnected: người dùng đã kết nối tài khoản Jira.
	Enabled() bool
	IsConnected(ctx context.Context, userID string) (bool, error)
	// SyncMember làm trên Jira việc đổi vai trò / rời project (role nil) của userID, bằng tài khoản Jira của byUserID.
	SyncMember(ctx context.Context, byUserID string, p domain.Project, userID string, role *domain.ProjectRole) *domain.JiraSync
}

// syncMember: nil khi không tích hợp Jira.
func (s *Service) syncMember(ctx context.Context, byUserID string, p domain.Project, userID string, role *domain.ProjectRole) *domain.JiraSync {
	if s.d.Jira == nil {
		return nil
	}
	return s.d.Jira.SyncMember(ctx, byUserID, p, userID, role)
}

type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d: d} }

// ---------- Project ----------

func (s *Service) List(ctx context.Context, actor domain.Actor, onlyMine bool) ([]domain.Project, error) {
	var member *string
	if !actor.IsAdmin() || onlyMine {
		member = &actor.ID
	}
	// Repository điền MyRole khi lọc theo thành viên; admin luôn là owner
	items, err := s.d.Projects.List(ctx, member)
	if err != nil {
		return nil, err
	}
	if actor.IsAdmin() {
		for i := range items {
			items[i].MyRole = domain.ProjectOwner
		}
	}
	return items, nil
}

type Detail struct {
	Project domain.Project
	Stories []domain.UserStory
	PM      []domain.PMRow
}

func (s *Service) Get(ctx context.Context, actor domain.Actor, id string) (Detail, error) {
	p, _, err := s.d.Auth.Require(ctx, actor, id, domain.PermView)
	if err != nil {
		return Detail{}, err
	}
	stories, err := s.d.Stories.List(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	rows, err := s.d.PM.List(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	return Detail{Project: p, Stories: stories, PM: rows}, nil
}

// Create tạo project, người tạo làm owner. withJira: tạo luôn project Jira và gắn (người tạo phải kết nối Jira);
// Jira lỗi không làm hỏng việc tạo project, kết quả nằm trong JiraSync.
// Create tạo project. Máy chủ bật Jira thì mọi project phải gắn Jira: người tạo phải đã kết nối Jira, project Jira
// cùng tên được tạo bằng tài khoản Jira của họ; Jira không tạo được (vd không có quyền quản trị Jira) thì project vừa
// tạo bị huỷ và trả lỗi của Jira.
func (s *Service) Create(ctx context.Context, actor domain.Actor, name string, description *string,
	meta app.RequestMeta) (domain.Project, *domain.JiraSync, error) {
	if _, err := domain.ValidateProjectName(name); err != nil {
		return domain.Project{}, nil, err
	}
	jiraOn := s.d.Jira != nil && s.d.Jira.Enabled()
	if jiraOn {
		ok, err := s.d.Jira.IsConnected(ctx, actor.ID)
		if err != nil {
			return domain.Project{}, nil, err
		}
		if !ok {
			return domain.Project{}, nil, domain.ErrJiraConnectRequired
		}
	}
	p, err := s.create(ctx, actor, name, description, nil)
	if err != nil {
		return p, nil, err
	}
	var sync *domain.JiraSync
	if jiraOn {
		var key string
		key, sync = s.d.Jira.CreateJiraProject(ctx, actor, p, meta)
		if key == "" {
			if err := s.d.Projects.Delete(ctx, p.ID); err != nil {
				return domain.Project{}, nil, err
			}
			return domain.Project{}, nil, jiraSyncError(sync)
		}
		p.JiraProjectKey = &key
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.create", "project", p.ID, map[string]any{"name": p.Name}))
	return p, sync, nil
}

// jiraSyncError đổi kết quả Jira không thành công thành lỗi trả cho người dùng.
func jiraSyncError(js *domain.JiraSync) error {
	if js == nil {
		return domain.ErrJiraUnavailable
	}
	switch js.Reason {
	case domain.ErrJiraNotConnected.Code:
		return domain.ErrJiraConnectRequired
	case "jira_rejected":
		return domain.JiraRejected(js.Message)
	case domain.ErrJiraNotConfigured.Code:
		return domain.ErrJiraNotConfigured
	}
	return domain.ErrJiraUnavailable
}

// CreateFromJira tạo project ReqSentinel cho project vừa tạo trên Jira (owner là lead của project Jira, đã kết nối
// Jira) và gắn luôn. Tài khoản owner bị khoá thì không tạo.
func (s *Service) CreateFromJira(ctx context.Context, ownerID, name string, description *string,
	jiraKey string) (domain.Project, error) {
	u, err := s.d.Users.GetByID(ctx, ownerID)
	if err != nil {
		return domain.Project{}, err
	}
	if !u.IsActive() {
		return domain.Project{}, domain.Forbidden("user_inactive", "Project owner account is not active")
	}
	owner := u.Actor()
	p, err := s.create(ctx, owner, truncateRunes(name, 255), description, &jiraKey)
	if err != nil {
		return p, err
	}
	s.d.Audit.Record(ctx, app.Audit(&owner, "", "project.create", "project", p.ID,
		map[string]any{"name": p.Name, "via": "jira", "jira_project_key": jiraKey}))
	return p, nil
}

func (s *Service) create(ctx context.Context, actor domain.Actor, name string, description, jiraKey *string) (domain.Project, error) {
	name, err := domain.ValidateProjectName(name)
	if err != nil {
		return domain.Project{}, err
	}
	var p domain.Project
	err = s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		if p, err = s.d.Projects.Create(ctx, actor.ID, name, description); err != nil {
			return err
		}
		if err := s.d.Members.Add(ctx, domain.Member{ProjectID: p.ID, UserID: actor.ID, Role: domain.ProjectOwner}); err != nil {
			return err
		}
		if jiraKey != nil {
			p.JiraProjectKey = jiraKey
			return s.d.Projects.SetJiraProject(ctx, p.ID, jiraKey)
		}
		return nil
	})
	if err != nil {
		return p, err
	}
	p.MyRole = domain.ProjectOwner
	return p, nil
}

func (s *Service) Update(ctx context.Context, actor domain.Actor, id string, name, description *string, meta app.RequestMeta) (domain.Project, error) {
	if _, _, err := s.d.Auth.Require(ctx, actor, id, domain.PermManageProject); err != nil {
		return domain.Project{}, err
	}
	if name != nil {
		n, err := domain.ValidateProjectName(*name)
		if err != nil {
			return domain.Project{}, err
		}
		name = &n
	}
	if err := s.d.Projects.Update(ctx, id, name, description); err != nil {
		return domain.Project{}, err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.update", "project", id, nil))
	p, _, err := s.d.Auth.Require(ctx, actor, id, domain.PermView)
	return p, err
}

func (s *Service) Delete(ctx context.Context, actor domain.Actor, id string, meta app.RequestMeta) error {
	p, _, err := s.d.Auth.Require(ctx, actor, id, domain.PermManageProject)
	if err != nil {
		return err
	}
	if err := domain.EnsureCanDeleteProject(actor, p); err != nil {
		return err
	}
	if err := s.d.Projects.Delete(ctx, id); err != nil {
		return err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.delete", "project", id, map[string]any{"name": p.Name}))
	return nil
}

// ---------- Thành viên ----------

func (s *Service) Members(ctx context.Context, actor domain.Actor, projectID string) ([]domain.Member, error) {
	if _, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermView); err != nil {
		return nil, err
	}
	return s.d.Members.List(ctx, projectID)
}

// ChangeMemberRole đổi vai trò rồi làm lại trên Jira bằng tài khoản Jira của người thao tác (nếu project gắn Jira).
func (s *Service) ChangeMemberRole(ctx context.Context, actor domain.Actor, projectID, userID string, role domain.ProjectRole, meta app.RequestMeta) (*domain.JiraSync, error) {
	if err := domain.ValidateInviteRole(role); err != nil {
		return nil, err
	}
	p, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermManageMembers)
	if err != nil {
		return nil, err
	}
	if err := domain.EnsureCreatorKept(p, userID, &role); err != nil {
		return nil, err
	}
	err = s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		target, err := s.member(ctx, projectID, userID)
		if err != nil {
			return err
		}
		owners, err := s.d.Members.CountOwners(ctx, projectID)
		if err != nil {
			return err
		}
		if err := domain.EnsureOwnerRemains(target, &role, owners); err != nil {
			return err
		}
		if err := s.d.Members.UpdateRole(ctx, projectID, userID, role); err != nil {
			return err
		}
		detail := map[string]any{"user_id": userID, "from": target.Role, "to": role}
		if !role.Can(domain.PermTriage) {
			n, err := s.d.Issues.UnassignUser(ctx, projectID, userID)
			if err != nil {
				return err
			}
			detail["unassigned_conflicts"] = n
		}
		s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.member_role_changed", "project", projectID, detail))
		u, err := s.d.Users.GetByID(ctx, userID)
		if err != nil {
			return err
		}
		return s.d.Events.Publish(ctx, app.NewEvent(s.d.NewID, s.d.Clock, domain.EventMemberRoleChanged, &actor,
			domain.Recipients(actor.ID, &userID), app.WithRecipient(map[string]any{
				"project_id": projectID, "project_name": p.Name, "role": role, "from_role": target.Role,
				"project_url": s.d.WebURL + "/projects/" + projectID,
			}, u)))
	})
	if err != nil {
		return nil, err
	}
	return s.syncMember(ctx, actor.ID, p, userID, &role), nil
}

// RemoveMember: owner xoá thành viên, hoặc thành viên tự rời project.
// Project gắn Jira thì người đó cũng được gỡ khỏi project Jira, bằng tài khoản Jira của người thao tác.
func (s *Service) RemoveMember(ctx context.Context, actor domain.Actor, projectID, userID string, meta app.RequestMeta) (*domain.JiraSync, error) {
	perm := domain.PermManageMembers
	if userID == actor.ID {
		perm = domain.PermView
	}
	p, _, err := s.d.Auth.Require(ctx, actor, projectID, perm)
	if err != nil {
		return nil, err
	}
	if err := domain.EnsureCreatorKept(p, userID, nil); err != nil {
		return nil, err
	}
	err = s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		target, err := s.member(ctx, projectID, userID)
		if err != nil {
			return err
		}
		owners, err := s.d.Members.CountOwners(ctx, projectID)
		if err != nil {
			return err
		}
		if err := domain.EnsureOwnerRemains(target, nil, owners); err != nil {
			return err
		}
		if err := s.d.Members.Remove(ctx, projectID, userID); err != nil {
			return err
		}
		n, err := s.d.Issues.UnassignUser(ctx, projectID, userID)
		if err != nil {
			return err
		}
		s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.member_removed", "project", projectID,
			map[string]any{"user_id": userID, "unassigned_conflicts": n}))
		if userID == actor.ID {
			return nil
		}
		u, err := s.d.Users.GetByID(ctx, userID)
		if err != nil {
			return err
		}
		return s.d.Events.Publish(ctx, app.NewEvent(s.d.NewID, s.d.Clock, domain.EventMemberRemoved, &actor,
			domain.Recipients(actor.ID, &userID), app.WithRecipient(map[string]any{
				"project_id": projectID, "project_name": p.Name, "role": target.Role,
				"app_url": s.d.WebURL + "/",
			}, u)))
	})
	if err != nil {
		return nil, err
	}
	return s.syncMember(ctx, actor.ID, p, userID, nil), nil
}

func (s *Service) member(ctx context.Context, projectID, userID string) (domain.Member, error) {
	m, err := s.d.Members.Get(ctx, projectID, userID)
	if err != nil {
		return domain.Member{}, err
	}
	if m == nil {
		return domain.Member{}, domain.NotFound("member_not_found", "Member not found")
	}
	return *m, nil
}

// ---------- Lời mời ----------

func (s *Service) Invite(ctx context.Context, actor domain.Actor, projectID, email string, role domain.ProjectRole, meta app.RequestMeta) (domain.Invitation, error) {
	email = domain.NormalizeEmail(email)
	if err := domain.ValidateEmail(email); err != nil {
		return domain.Invitation{}, err
	}
	if err := domain.ValidateInviteRole(role); err != nil {
		return domain.Invitation{}, err
	}
	p, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermManageMembers)
	if err != nil {
		return domain.Invitation{}, err
	}

	// Người được mời đã có tài khoản thì gửi thêm thông báo in-app
	var inviteeID *string
	locale := actor.Locale // người nhận chưa có tài khoản → email theo ngôn ngữ của người mời
	if u, err := s.d.Users.GetByEmail(ctx, email); err == nil {
		inviteeID, locale = &u.ID, u.PreferredLocale()
		if m, err := s.d.Members.Get(ctx, projectID, u.ID); err != nil {
			return domain.Invitation{}, err
		} else if m != nil {
			return domain.Invitation{}, domain.Conflict("already_member", "This user is already a member of the project")
		}
	} else if !domain.IsNotFound(err) {
		return domain.Invitation{}, err
	}

	var inv domain.Invitation
	err = s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		// Mời lại cùng email → thu hồi lời mời cũ, tạo lời mời mới (link mới)
		if old, err := s.d.Invitations.FindPending(ctx, projectID, email); err != nil {
			return err
		} else if old != nil {
			if err := s.d.Invitations.SetStatus(ctx, old.ID, domain.InvitationRevoked, s.d.Clock()); err != nil {
				return err
			}
		}
		raw, hash := s.d.Opaque.New()
		now := s.d.Clock()
		inv, err = s.d.Invitations.Create(ctx, domain.Invitation{
			ProjectID: projectID, Email: email, Role: role, Status: domain.InvitationPending,
			InvitedBy: actor.ID, ExpiresAt: now.Add(domain.InvitationTTL),
		}, hash)
		if err != nil {
			return err
		}
		inv.ProjectName, inv.InviterName = p.Name, actor.DisplayName()
		return s.d.Events.Publish(ctx, app.NewEvent(s.d.NewID, s.d.Clock, domain.EventMemberInvited, &actor,
			domain.Recipients(actor.ID, inviteeID), map[string]any{
				"invitation_id": inv.ID,
				"project_id":    projectID,
				"project_name":  p.Name,
				"email":         email,
				"role":          role,
				"inviter_name":  actor.DisplayName(),
				"accept_url":    s.d.WebURL + "/invitations/" + raw,
				"locale":        locale,
				"expires_at":    inv.ExpiresAt,
			}))
	})
	if err != nil {
		return inv, err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.member_invited", "project", projectID,
		map[string]any{"email": email, "role": role}))
	return inv, nil
}

func (s *Service) PendingInvitations(ctx context.Context, actor domain.Actor, projectID string) ([]domain.Invitation, error) {
	if _, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermManageMembers); err != nil {
		return nil, err
	}
	return s.d.Invitations.ListPending(ctx, projectID)
}

func (s *Service) RevokeInvitation(ctx context.Context, actor domain.Actor, projectID, invitationID string, meta app.RequestMeta) error {
	if _, _, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermManageMembers); err != nil {
		return err
	}
	inv, err := s.d.Invitations.Get(ctx, invitationID)
	if err != nil || inv.ProjectID != projectID {
		return domain.NotFound("invitation_not_found", "Invitation not found")
	}
	if inv.Status != domain.InvitationPending {
		return domain.Conflict("invitation_not_pending", "Invitation is no longer pending")
	}
	if err := s.d.Invitations.SetStatus(ctx, inv.ID, domain.InvitationRevoked, s.d.Clock()); err != nil {
		return err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.invitation_revoked", "project", projectID,
		map[string]any{"email": inv.Email}))
	return nil
}

// PreviewInvitation cho trang chấp nhận lời mời (chưa cần đăng nhập).
func (s *Service) PreviewInvitation(ctx context.Context, token string) (domain.Invitation, error) {
	inv, err := s.d.Invitations.GetByTokenHash(ctx, s.d.Opaque.Hash(token))
	if err != nil {
		return inv, domain.NotFound("invitation_not_found", "Invitation not found")
	}
	if inv.Status == domain.InvitationPending && inv.Expired(s.d.Clock()) {
		return inv, domain.Conflict("invitation_expired", "This invitation has expired")
	}
	return inv, nil
}

func (s *Service) AcceptInvitation(ctx context.Context, actor domain.Actor, token string, meta app.RequestMeta) (domain.Project, error) {
	inv, err := s.d.Invitations.GetByTokenHash(ctx, s.d.Opaque.Hash(token))
	if err != nil {
		return domain.Project{}, domain.NotFound("invitation_not_found", "Invitation not found")
	}
	if err := inv.CheckAcceptable(actor.Email, s.d.Clock()); err != nil {
		return domain.Project{}, err
	}
	err = s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		existing, err := s.d.Members.Get(ctx, inv.ProjectID, actor.ID)
		if err != nil {
			return err
		}
		if existing == nil {
			if err := s.d.Members.Add(ctx, domain.Member{ProjectID: inv.ProjectID, UserID: actor.ID,
				Role: inv.Role}); err != nil {
				return err
			}
		}
		if err := s.d.Invitations.SetStatus(ctx, inv.ID, domain.InvitationAccepted, s.d.Clock()); err != nil {
			return err
		}
		return s.d.Events.Publish(ctx, app.NewEvent(s.d.NewID, s.d.Clock, domain.EventMemberJoined, &actor,
			domain.Recipients(actor.ID, &inv.InvitedBy), map[string]any{
				"project_id": inv.ProjectID, "project_name": inv.ProjectName,
				"member_name": actor.DisplayName(), "role": inv.Role,
			}))
	})
	if err != nil {
		return domain.Project{}, err
	}
	s.d.Audit.Record(ctx, app.Audit(&actor, meta.IP, "project.member_joined", "project", inv.ProjectID,
		map[string]any{"role": inv.Role}))
	p, _, err := s.d.Auth.Require(ctx, actor, inv.ProjectID, domain.PermView)
	if err != nil {
		return p, err
	}
	// Thêm vào project Jira bằng tài khoản Jira của người mời (người mới thường chưa có quyền quản trị Jira);
	// không được thì worker đồng bộ thành viên làm lại bằng tài khoản owner.
	if m, err := s.d.Members.Get(ctx, p.ID, actor.ID); err == nil && m != nil {
		s.syncMember(ctx, inv.InvitedBy, p, actor.ID, &m.Role)
	}
	return p, nil
}

// ApplyJiraMembership ghi thay đổi thành viên làm trên Jira (role nil = rời project), theo đúng luật của
// ReqSentinel: người tạo project luôn là owner, project luôn còn owner, tài khoản bị khoá không được thêm,
// người rời project / thành viewer thì bỏ giao các conflict. Không có người thao tác trên ReqSentinel nên nhật ký
// ghi là hệ thống, kèm via=jira.
func (s *Service) ApplyJiraMembership(ctx context.Context, projectID, userID string, role *domain.ProjectRole) error {
	if role != nil {
		if err := domain.ValidateInviteRole(*role); err != nil {
			return err
		}
	}
	p, err := s.d.Projects.Get(ctx, projectID)
	if err != nil {
		return err
	}
	if err := domain.EnsureCreatorKept(p, userID, role); err != nil {
		return err
	}
	return s.d.Tx.WithinTx(ctx, func(ctx context.Context) error {
		target, err := s.d.Members.Get(ctx, projectID, userID)
		if err != nil {
			return err
		}
		switch {
		case target == nil && role == nil:
			return nil
		case target == nil:
			u, err := s.d.Users.GetByID(ctx, userID)
			if err != nil {
				return err
			}
			if !u.IsActive() {
				return domain.Forbidden("user_inactive", "User account is not active")
			}
			if err := s.d.Members.Add(ctx, domain.Member{ProjectID: projectID, UserID: userID, Role: *role}); err != nil {
				return err
			}
			s.d.Audit.Record(ctx, app.Audit(nil, "", "project.member_joined", "project", projectID,
				map[string]any{"user_id": userID, "role": *role, "via": "jira"}))
			return nil
		case role != nil && target.Role == *role:
			return nil
		}
		owners, err := s.d.Members.CountOwners(ctx, projectID)
		if err != nil {
			return err
		}
		if err := domain.EnsureOwnerRemains(*target, role, owners); err != nil {
			return err
		}
		if role == nil {
			if err := s.d.Members.Remove(ctx, projectID, userID); err != nil {
				return err
			}
		} else if err := s.d.Members.UpdateRole(ctx, projectID, userID, *role); err != nil {
			return err
		}
		detail := map[string]any{"user_id": userID, "via": "jira"}
		if role == nil || !role.Can(domain.PermTriage) {
			n, err := s.d.Issues.UnassignUser(ctx, projectID, userID)
			if err != nil {
				return err
			}
			detail["unassigned_conflicts"] = n
		}
		action := "project.member_removed"
		if role != nil {
			action = "project.member_role_changed"
			detail["from"], detail["to"] = target.Role, *role
		}
		s.d.Audit.Record(ctx, app.Audit(nil, "", action, "project", projectID, detail))
		return nil
	})
}

func truncateRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// Activity: nhật ký thao tác trong dự án (ai làm gì, lúc nào) — chỉ chủ dự án và admin xem được.
// Không cần kết nối Jira như các thao tác ghi; không trả IP của thành viên.
func (s *Service) Activity(ctx context.Context, actor domain.Actor, projectID string, f domain.AuditFilter) ([]domain.AuditEntry, int, error) {
	_, role, err := s.d.Auth.Require(ctx, actor, projectID, domain.PermView)
	if err != nil {
		return nil, 0, err
	}
	if !role.Can(domain.PermManageProject) {
		return nil, 0, domain.Forbidden("project_forbidden", "Only the project owner can see the activity log")
	}
	f.ActorID = nil
	f.ProjectID = &projectID
	items, total, err := s.d.History.List(ctx, f)
	for i := range items {
		items[i].IP = nil
	}
	return items, total, err
}
