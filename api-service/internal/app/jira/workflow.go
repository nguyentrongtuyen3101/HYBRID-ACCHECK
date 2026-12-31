package jira

import (
	"context"
	"time"

	"reqsentinel/api/internal/domain"
)

// Mỗi project Jira đang gắn được cài workflow có đúng 7 trạng thái của ReqSentinel (To Do, In Progress, Pending,
// Review, Reopened, Done, Cancel) và cùng luật chuyển, để trạng thái hai bên khớp 1-1. Việc này cần quyền quản trị
// Jira nên làm bằng tài khoản hệ thống; chưa có thì thử bằng người được truyền vào, lỗi thì chỉ ghi log (đồng bộ
// trạng thái khi đó theo nhóm trạng thái Jira).

// workflowRetry: cài lỗi thì chờ chừng này mới thử lại.
const workflowRetry = time.Hour

// ensureWorkflow cài workflow cho project Jira key. Mỗi project chỉ cài một lần trong một lần chạy máy chủ.
func (s *Service) ensureWorkflow(ctx context.Context, userID, key string) {
	if userID == "" || key == "" {
		return
	}
	if v, ok := s.workflows.Load(key); ok {
		if failedAt, failed := v.(time.Time); !failed || s.d.Clock().Sub(failedAt) < workflowRetry {
			return
		}
	}
	var changed bool
	err := do(ctx, s, userID, func(a domain.JiraAuth) error {
		// Màn hình issue phải có Time tracking thì mới đặt được Original Estimate; lỗi ở bước này chỉ ghi log.
		if added, err := s.d.Client.EnsureScreenField(ctx, a, key, "timetracking"); err != nil {
			s.d.Log.WarnContext(ctx, "jira time tracking field not added to screens", "jira_project", key, "err", err)
		} else if added {
			s.d.Log.InfoContext(ctx, "jira time tracking field added to screens", "jira_project", key)
		}
		var err error
		changed, err = s.d.Client.EnsureWorkflow(ctx, a, key, domain.JiraWorkflow())
		return err
	})
	if err != nil {
		s.d.Log.WarnContext(ctx, "jira workflow not applied", "jira_project", key, "err", err)
		s.workflows.Store(key, s.d.Clock())
		return
	}
	s.workflows.Store(key, true)
	if changed {
		s.d.Log.InfoContext(ctx, "jira workflow updated with ReqSentinel statuses", "jira_project", key)
	}
}
