package postgres

import (
	"context"
	"time"

	"reqsentinel/api/internal/domain"
)

// JiraLinkRepo lưu kết nối Jira của từng người dùng (token đã mã hoá ở tầng app).
type JiraLinkRepo struct{ db *DB }

func NewJiraLinkRepo(db *DB) *JiraLinkRepo { return &JiraLinkRepo{db: db} }

func (r *JiraLinkRepo) Get(ctx context.Context, userID string) (domain.JiraLink, error) {
	var l domain.JiraLink
	err := r.db.q(ctx).QueryRow(ctx, `
		SELECT user_id, cloud_id, account_id, display_name, access_token, refresh_token, expires_at, updated_at, projects_baselined, profile_at, coalesce(email, '')
		FROM jira_links WHERE user_id = $1`, userID).
		Scan(&l.UserID, &l.CloudID, &l.AccountID, &l.DisplayName, &l.AccessToken, &l.RefreshToken, &l.ExpiresAt, &l.UpdatedAt, &l.ProjectsBaselined, &l.ProfileAt, &l.Email)
	return l, notFound(err)
}

func (r *JiraLinkRepo) Put(ctx context.Context, l domain.JiraLink) error {
	_, err := r.db.q(ctx).Exec(ctx, `
		INSERT INTO jira_links (user_id, cloud_id, account_id, display_name, access_token, refresh_token, expires_at,
			updated_at, profile_at, email)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8, $9)
		ON CONFLICT (user_id) DO UPDATE SET
			cloud_id = EXCLUDED.cloud_id, account_id = EXCLUDED.account_id, display_name = EXCLUDED.display_name,
			email = EXCLUDED.email,
			access_token = EXCLUDED.access_token, refresh_token = EXCLUDED.refresh_token,
			expires_at = EXCLUDED.expires_at, updated_at = EXCLUDED.updated_at, profile_at = EXCLUDED.profile_at,
			reported_at = NULL`,
		l.UserID, l.CloudID, l.AccountID, l.DisplayName, l.AccessToken, l.RefreshToken, l.ExpiresAt, l.UpdatedAt, l.Email)
	return err
}

// System: kết nối Jira của quản trị viên ReqSentinel đang hoạt động (kết nối mới nhất nếu có nhiều quản trị viên).
func (r *JiraLinkRepo) System(ctx context.Context) (domain.JiraLink, error) {
	var l domain.JiraLink
	err := r.db.q(ctx).QueryRow(ctx, `
		SELECT j.user_id, j.cloud_id, j.account_id, j.display_name, j.access_token, j.refresh_token, j.expires_at,
			j.updated_at, j.projects_baselined, j.profile_at, coalesce(j.email, '')
		FROM jira_links j JOIN users u ON u.id = j.user_id
		WHERE u.role = 'admin' AND u.status = 'active' ORDER BY j.updated_at DESC LIMIT 1`).
		Scan(&l.UserID, &l.CloudID, &l.AccountID, &l.DisplayName, &l.AccessToken, &l.RefreshToken, &l.ExpiresAt,
			&l.UpdatedAt, &l.ProjectsBaselined, &l.ProfileAt, &l.Email)
	return l, notFound(err)
}

func (r *JiraLinkRepo) Delete(ctx context.Context, userID string) error {
	_, err := r.db.q(ctx).Exec(ctx, `DELETE FROM jira_links WHERE user_id = $1`, userID)
	return err
}

func (r *JiraLinkRepo) SwapTokens(ctx context.Context, l domain.JiraLink, oldRefresh []byte) (bool, error) {
	tag, err := r.db.q(ctx).Exec(ctx, `
		UPDATE jira_links SET access_token = $2, refresh_token = $3, expires_at = $4, updated_at = $5
		WHERE user_id = $1 AND refresh_token = $6`,
		l.UserID, l.AccessToken, l.RefreshToken, l.ExpiresAt, l.UpdatedAt, oldRefresh)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// GetByAccount: kết nối có accountId Atlassian này (để biết người sửa trên Jira là ai trong ReqSentinel).
func (r *JiraLinkRepo) GetByAccount(ctx context.Context, accountID string) (domain.JiraLink, error) {
	var l domain.JiraLink
	err := r.db.q(ctx).QueryRow(ctx, `
		SELECT user_id, cloud_id, account_id, display_name, access_token, refresh_token, expires_at, updated_at, projects_baselined, profile_at
		FROM jira_links WHERE account_id = $1 ORDER BY updated_at DESC LIMIT 1`, accountID).
		Scan(&l.UserID, &l.CloudID, &l.AccountID, &l.DisplayName, &l.AccessToken, &l.RefreshToken, &l.ExpiresAt, &l.UpdatedAt, &l.ProjectsBaselined, &l.ProfileAt)
	return l, notFound(err)
}

// ReaderForProject: một thành viên của project đã kết nối Jira (ưu tiên owner, rồi editor) để đọc Jira khi đồng bộ
// ngược. Chỉ dùng để ĐỌC; mọi thao tác ghi lên Jira vẫn đi bằng tài khoản của chính người thao tác.
func (r *JiraLinkRepo) ReaderForProject(ctx context.Context, projectID string) (string, error) {
	var id string
	err := r.db.q(ctx).QueryRow(ctx, `
		SELECT j.user_id FROM jira_links j JOIN project_members m ON m.user_id = j.user_id AND m.project_id = $1
		ORDER BY CASE m.role WHEN 'owner' THEN 0 WHEN 'editor' THEN 1 ELSE 2 END, j.updated_at DESC LIMIT 1`, projectID).
		Scan(&id)
	return id, notFound(err)
}

func (r *JiraLinkRepo) All(ctx context.Context) ([]domain.JiraLink, error) {
	rows, err := r.db.q(ctx).Query(ctx, `
		SELECT user_id, cloud_id, account_id, display_name, access_token, refresh_token, expires_at, updated_at, projects_baselined, profile_at
		FROM jira_links ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.JiraLink{}
	for rows.Next() {
		var l domain.JiraLink
		if err := rows.Scan(&l.UserID, &l.CloudID, &l.AccountID, &l.DisplayName, &l.AccessToken, &l.RefreshToken,
			&l.ExpiresAt, &l.UpdatedAt, &l.ProjectsBaselined, &l.ProfileAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *JiraLinkRepo) ClaimProject(ctx context.Context, jiraProjectID string) (bool, error) {
	tag, err := r.db.q(ctx).Exec(ctx,
		`INSERT INTO jira_projects_seen (jira_project_id) VALUES ($1) ON CONFLICT DO NOTHING`, jiraProjectID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (r *JiraLinkRepo) UnclaimProject(ctx context.Context, jiraProjectID string) error {
	_, err := r.db.q(ctx).Exec(ctx, `DELETE FROM jira_projects_seen WHERE jira_project_id = $1`, jiraProjectID)
	return err
}

func (r *JiraLinkRepo) SetProjectsBaselined(ctx context.Context, userID string) error {
	_, err := r.db.q(ctx).Exec(ctx, `UPDATE jira_links SET projects_baselined = true WHERE user_id = $1`, userID)
	return err
}

func (r *JiraLinkRepo) DueForReport(ctx context.Context, before time.Time, limit int) ([]domain.JiraLink, error) {
	rows, err := r.db.q(ctx).Query(ctx, `
		SELECT user_id, cloud_id, account_id, display_name, access_token, refresh_token, expires_at, updated_at, projects_baselined, profile_at
		FROM jira_links WHERE reported_at IS NULL OR reported_at < $1
		ORDER BY reported_at NULLS FIRST LIMIT $2`, before, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []domain.JiraLink{}
	for rows.Next() {
		var l domain.JiraLink
		if err := rows.Scan(&l.UserID, &l.CloudID, &l.AccountID, &l.DisplayName, &l.AccessToken, &l.RefreshToken,
			&l.ExpiresAt, &l.UpdatedAt, &l.ProjectsBaselined, &l.ProfileAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *JiraLinkRepo) MarkReported(ctx context.Context, userIDs []string, at time.Time) error {
	_, err := r.db.q(ctx).Exec(ctx, `UPDATE jira_links SET reported_at = $2 WHERE user_id = ANY($1::uuid[])`, userIDs, at)
	return err
}

func (r *JiraLinkRepo) SetProfile(ctx context.Context, userID, displayName string, at time.Time) error {
	_, err := r.db.q(ctx).Exec(ctx,
		`UPDATE jira_links SET display_name = $2, profile_at = $3 WHERE user_id = $1`,
		userID, displayName, at)
	return err
}

func (r *JiraLinkRepo) MemberSnapshot(ctx context.Context, projectID string) (map[string]string, error) {
	rows, err := r.db.q(ctx).Query(ctx,
		`SELECT account_id, role_id FROM jira_member_snapshot WHERE project_id = $1`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var a, role string
		if err := rows.Scan(&a, &role); err != nil {
			return nil, err
		}
		out[a] = role
	}
	return out, rows.Err()
}

func (r *JiraLinkRepo) SetMemberSnapshot(ctx context.Context, projectID, accountID, roleID string) error {
	if roleID == "" {
		_, err := r.db.q(ctx).Exec(ctx,
			`DELETE FROM jira_member_snapshot WHERE project_id = $1 AND account_id = $2`, projectID, accountID)
		return err
	}
	_, err := r.db.q(ctx).Exec(ctx, `
		INSERT INTO jira_member_snapshot (project_id, account_id, role_id) VALUES ($1, $2, $3)
		ON CONFLICT (project_id, account_id) DO UPDATE SET role_id = EXCLUDED.role_id`, projectID, accountID, roleID)
	return err
}

// JiraReactionRepo lưu cảm xúc trên bình luận Jira.
type JiraReactionRepo struct{ db *DB }

func NewJiraReactionRepo(db *DB) *JiraReactionRepo { return &JiraReactionRepo{db: db} }

func (r *JiraReactionRepo) List(ctx context.Context, projectID, issueKey string) ([]domain.JiraCommentReaction, error) {
	rows, err := r.db.q(ctx).Query(ctx, `
		SELECT x.comment_id, x.emoji, x.user_id, coalesce(nullif(trim(u.full_name), ''), u.email)
		FROM jira_comment_reactions x JOIN users u ON u.id = x.user_id
		WHERE x.project_id = $1 AND x.issue_key = $2
		ORDER BY x.created_at, x.user_id`, projectID, issueKey)
	if err != nil {
		return nil, err
	}
	return collect(rows, func(s scanner) (domain.JiraCommentReaction, error) {
		var x domain.JiraCommentReaction
		return x, s.Scan(&x.CommentID, &x.Emoji, &x.UserID, &x.UserName)
	})
}

func (r *JiraReactionRepo) Toggle(ctx context.Context, projectID, issueKey, commentID, userID, emoji string) (bool, error) {
	tag, err := r.db.q(ctx).Exec(ctx, `
		DELETE FROM jira_comment_reactions WHERE project_id = $1 AND comment_id = $2 AND user_id = $3 AND emoji = $4`,
		projectID, commentID, userID, emoji)
	if err != nil || tag.RowsAffected() > 0 {
		return false, err
	}
	_, err = r.db.q(ctx).Exec(ctx, `
		INSERT INTO jira_comment_reactions (project_id, issue_key, comment_id, user_id, emoji) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT DO NOTHING`, projectID, issueKey, commentID, userID, emoji)
	return err == nil, err
}

func (r *JiraReactionRepo) DeleteComment(ctx context.Context, projectID, commentID string) error {
	if _, err := r.db.q(ctx).Exec(ctx, `DELETE FROM jira_comment_reactions WHERE project_id = $1 AND comment_id = $2`,
		projectID, commentID); err != nil {
		return err
	}
	_, err := r.db.q(ctx).Exec(ctx, `
		DELETE FROM jira_comment_threads WHERE project_id = $1 AND (comment_id = $2 OR parent_id = $2)`,
		projectID, commentID)
	return err
}

func (r *JiraReactionRepo) Parents(ctx context.Context, projectID, issueKey string) (map[string]string, error) {
	rows, err := r.db.q(ctx).Query(ctx, `
		SELECT comment_id, parent_id FROM jira_comment_threads WHERE project_id = $1 AND issue_key = $2`,
		projectID, issueKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, parent string
		if err := rows.Scan(&id, &parent); err != nil {
			return nil, err
		}
		out[id] = parent
	}
	return out, rows.Err()
}

func (r *JiraReactionRepo) SetParent(ctx context.Context, projectID, issueKey, commentID, parentID string) error {
	_, err := r.db.q(ctx).Exec(ctx, `
		INSERT INTO jira_comment_threads (project_id, issue_key, comment_id, parent_id) VALUES ($1, $2, $3, $4)
		ON CONFLICT (project_id, comment_id) DO UPDATE SET parent_id = EXCLUDED.parent_id`,
		projectID, issueKey, commentID, parentID)
	return err
}
