package domain

import (
	"strings"
	"time"
	"unicode/utf8"
)

type Project struct {
	ID          string
	Name        string
	Description *string
	OwnerID     *string // người tạo project
	OwnerEmail  *string
	CreatedAt   time.Time
	// JiraProjectKey: project Jira gắn với project này (vd "RS"), nil = chưa gắn
	JiraProjectKey *string
	// JiraAutoPush: xung đột mới phát hiện được tự đẩy lên Jira
	JiraAutoPush bool

	UserStoryCount int
	PMRowCount     int
	RunCount       int
	OpenIssueCount int
	MyRole         ProjectRole // role của người đang xem (điền ở tầng app)
}

func ValidateProjectName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 255 {
		return "", Validation("invalid_project_name", "Project name must be 1-255 characters")
	}
	return name, nil
}

// ---------- Role trong project ----------

type ProjectRole string

const (
	ProjectOwner  ProjectRole = "owner"
	ProjectEditor ProjectRole = "editor"
	ProjectViewer ProjectRole = "viewer"
)

func (r ProjectRole) Valid() bool {
	return r == ProjectOwner || r == ProjectEditor || r == ProjectViewer
}

// Permission là quyền thao tác trong 1 project.
type Permission int

const (
	PermView          Permission = iota // xem project, kết quả, báo cáo
	PermComment                         // bình luận conflict
	PermEdit                            // sửa user story / PM / từ điển, import
	PermRunAnalysis                     // chạy phân tích
	PermTriage                          // đổi trạng thái, giao conflict
	PermManageMembers                   // mời / đổi role / xoá thành viên
	PermManageProject                   // đổi tên, xoá project
)

var rolePermissions = map[ProjectRole]map[Permission]bool{
	ProjectViewer: {PermView: true, PermComment: true},
	ProjectEditor: {PermView: true, PermComment: true, PermEdit: true, PermRunAnalysis: true, PermTriage: true},
	ProjectOwner: {PermView: true, PermComment: true, PermEdit: true, PermRunAnalysis: true, PermTriage: true,
		PermManageMembers: true, PermManageProject: true},
}

func (r ProjectRole) Can(p Permission) bool { return rolePermissions[r][p] }

// EffectiveRole: admin hệ thống được coi là owner của mọi project.
func EffectiveRole(actor Actor, membership *Member) (ProjectRole, bool) {
	if actor.IsAdmin() {
		return ProjectOwner, true
	}
	if membership == nil {
		return "", false
	}
	return membership.Role, true
}

type Member struct {
	ProjectID string
	UserID    string
	Email     string
	FullName  string
	Role      ProjectRole
	AddedAt   time.Time
	// JiraConnected: thành viên đã kết nối tài khoản Jira của mình
	JiraConnected bool
	// Ảnh đại diện (như domain.User)
	AvatarURL       *string
	AvatarUpdatedAt *time.Time
}

// ErrProjectCreatorProtected: người tạo project không bị xoá / hạ quyền (kể cả bởi owner khác hay admin)
// và cũng không tự rời được, để project luôn có người chịu trách nhiệm.
var ErrProjectCreatorProtected = Forbidden("project_creator_protected",
	"The project creator cannot be removed or lose the owner role")

// EnsureCreatorKept: target là người tạo project p thì chỉ được giữ role owner.
func EnsureCreatorKept(p Project, userID string, newRole *ProjectRole) error {
	if p.OwnerID == nil || *p.OwnerID != userID {
		return nil
	}
	if newRole != nil && *newRole == ProjectOwner {
		return nil
	}
	return ErrProjectCreatorProtected
}

// EnsureCanDeleteProject: chỉ người tạo project (hoặc admin hệ thống) được xoá project; owner được mời thêm thì
// không, để không xoá mất project của người khác.
func EnsureCanDeleteProject(actor Actor, p Project) error {
	if actor.IsAdmin() || p.OwnerID == nil || *p.OwnerID == actor.ID {
		return nil
	}
	return Forbidden("project_delete_creator_only", "Only the project creator can delete this project")
}

// EnsureOwnerRemains: không cho thao tác làm project mất owner cuối cùng.
func EnsureOwnerRemains(target Member, newRole *ProjectRole, ownerCount int) error {
	if target.Role != ProjectOwner {
		return nil
	}
	stillOwner := newRole != nil && *newRole == ProjectOwner
	if !stillOwner && ownerCount <= 1 {
		return Validation("last_owner", "A project must keep at least one owner")
	}
	return nil
}
