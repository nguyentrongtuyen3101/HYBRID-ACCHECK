package jira

import (
	"context"
	"time"

	"reqsentinel/api/internal/domain"
)

// Jira tự gửi email cho mọi thay đổi trên issue, link trong email dẫn sang Jira. ReqSentinel đã tự gửi email
// (dẫn về webapp) cho những thao tác này, nên mỗi project Jira đang gắn được gán một notification scheme rỗng:
// Jira không gửi email nữa. Việc này cần quyền quản trị Jira của người có token (owner / người tạo project);
// không làm được thì chỉ ghi log, Jira vẫn gửi email như cũ.
const (
	silentSchemeName        = "ReqSentinel - no email"
	silentSchemeDescription = "Created by ReqSentinel: no Jira email notifications. ReqSentinel sends its own emails, linking back to ReqSentinel."
)

// silenceRetry: gán lỗi (vd người có token không phải quản trị Jira) thì chờ chừng này mới thử lại.
const silenceRetry = time.Hour

// silenceProject gán scheme rỗng cho project Jira key bằng token của userID. Mỗi project chỉ gán một lần trong
// một lần chạy máy chủ (gán thành công thì không gọi lại ở các chu kỳ sau; lỗi thì thử lại sau silenceRetry).
func (s *Service) silenceProject(ctx context.Context, userID, key string) {
	if userID == "" || key == "" {
		return
	}
	if v, ok := s.silenced.Load(key); ok {
		if failedAt, failed := v.(time.Time); !failed || s.d.Clock().Sub(failedAt) < silenceRetry {
			return
		}
	}
	err := do(ctx, s, userID, func(a domain.JiraAuth) error {
		id, err := s.silentScheme(ctx, a)
		if err != nil {
			return err
		}
		return s.d.Client.SetProjectNotificationScheme(ctx, a, key, id)
	})
	if err != nil {
		s.d.Log.WarnContext(ctx, "jira notification scheme not applied", "jira_project", key, "err", err)
		s.silenced.Store(key, s.d.Clock())
		return
	}
	s.silenced.Store(key, true)
	s.d.Log.InfoContext(ctx, "jira email notifications turned off", "jira_project", key)
}

// silentScheme: id của scheme rỗng, tạo nếu site chưa có.
func (s *Service) silentScheme(ctx context.Context, a domain.JiraAuth) (string, error) {
	s.schemeMu.Lock()
	defer s.schemeMu.Unlock()
	if s.schemeID != "" {
		return s.schemeID, nil
	}
	id, err := s.d.Client.FindNotificationScheme(ctx, a, silentSchemeName)
	if err != nil {
		return "", err
	}
	if id == "" {
		if id, err = s.d.Client.CreateNotificationScheme(ctx, a, silentSchemeName, silentSchemeDescription); err != nil {
			return "", err
		}
	}
	s.schemeID = id
	return id, nil
}
