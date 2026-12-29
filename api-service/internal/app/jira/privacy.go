package jira

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"reqsentinel/api/internal/app"
	"reqsentinel/api/internal/domain"
)

// ---------- Báo cáo dữ liệu cá nhân cho Atlassian (Personal Data Reporting API) ----------
//
// ReqSentinel lưu accountId và tên Jira của người đã kết nối, nên phải định kỳ báo các accountId đó cho Atlassian.
// Atlassian trả về tài khoản đã đóng (xoá kết nối, tức xoá accountId, tên và token) và tài khoản đã đổi thông tin
// (đọc lại tên bằng token của chính người đó; không đọc được thì xoá kết nối). Mỗi tài khoản báo không dày hơn chu kỳ
// (mặc định 7 ngày, hoặc theo Cycle-Period Atlassian trả về).

// defaultReportCycle: chu kỳ báo mặc định của Atlassian.
const defaultReportCycle = 7 * 24 * time.Hour

// reportBatch: số tài khoản mỗi lần gọi (Atlassian cho tối đa 90).
const reportBatch = 90

// maxReportBatches: trần số lần gọi trong một lượt (lượt sau làm tiếp).
const maxReportBatches = 20

var reportCycle atomic.Int64

func cycle() time.Duration {
	if c := time.Duration(reportCycle.Load()); c > 0 {
		return c
	}
	return defaultReportCycle
}

// ReportPersonalData báo các tài khoản Jira đến hạn cho Atlassian và xử lý kết quả (worker gọi định kỳ).
func (s *Service) ReportPersonalData(ctx context.Context) error {
	if !s.Enabled() {
		return nil
	}
	for range maxReportBatches {
		now := s.d.Clock()
		due, err := s.d.Links.DueForReport(ctx, now.Add(-cycle()), reportBatch)
		if err != nil || len(due) == 0 {
			return err
		}
		if err := s.reportBatch(ctx, now, due); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) reportBatch(ctx context.Context, now time.Time, due []domain.JiraLink) error {
	accounts := make([]domain.JiraAccountReport, 0, len(due))
	users := map[string][]string{} // accountId → user id (một tài khoản Jira có thể gắn nhiều người dùng)
	ids := make([]string, 0, len(due))
	for _, l := range due {
		ids = append(ids, l.UserID)
		if l.AccountID == "" || l.AccountID == "unknown" {
			continue
		}
		if _, ok := users[l.AccountID]; !ok {
			accounts = append(accounts, domain.JiraAccountReport{AccountID: l.AccountID, UpdatedAt: l.ProfileAt})
		}
		users[l.AccountID] = append(users[l.AccountID], l.UserID)
	}
	if len(accounts) > 0 {
		res, err := s.report(ctx, due, accounts)
		if err != nil {
			return err
		}
		if res.Cycle >= time.Hour && res.Cycle <= 90*24*time.Hour {
			reportCycle.Store(int64(res.Cycle))
		}
		for _, acc := range res.Closed {
			for _, uid := range users[acc] {
				s.erase(ctx, uid, "closed")
			}
		}
		for _, acc := range res.Updated {
			for _, uid := range users[acc] {
				s.refreshProfile(ctx, uid, now)
			}
		}
	}
	return s.d.Links.MarkReported(ctx, ids, now)
}

// report gọi API bằng token của một người đã kết nối còn dùng được (Atlassian khuyên dùng token của chủ app;
// ReqSentinel không biết ai là chủ app nên lấy người đầu tiên trong lô có token hợp lệ).
func (s *Service) report(ctx context.Context, due []domain.JiraLink, accounts []domain.JiraAccountReport) (domain.JiraReportResult, error) {
	var lastErr error = domain.ErrJiraNotConnected
	for _, l := range due {
		res, err := call(ctx, s, l.UserID, func(a domain.JiraAuth) (domain.JiraReportResult, error) {
			return s.d.Client.ReportAccounts(ctx, a.AccessToken, accounts)
		})
		if !errors.Is(err, domain.ErrJiraNotConnected) && !domain.IsNotFound(err) {
			return res, err
		}
		lastErr = err
	}
	return domain.JiraReportResult{}, lastErr
}

// erase xoá kết nối Jira (accountId, tên, token) của người dùng.
func (s *Service) erase(ctx context.Context, userID, reason string) {
	if err := s.d.Links.Delete(ctx, userID); err != nil {
		s.d.Log.WarnContext(ctx, "jira personal data erase failed", "user_id", userID, "err", err)
		return
	}
	s.d.Audit.Record(ctx, app.Audit(nil, "", "jira.data_erased", "user", userID, map[string]any{"reason": reason}))
}

// refreshProfile đọc lại tên Jira bằng token của chính người đó; token không còn dùng được thì xoá kết nối.
func (s *Service) refreshProfile(ctx context.Context, userID string, now time.Time) {
	me, err := call(ctx, s, userID, func(a domain.JiraAuth) (domain.JiraUser, error) {
		return s.d.Client.Myself(ctx, a)
	})
	switch {
	case errors.Is(err, domain.ErrJiraNotConnected) || domain.IsNotFound(err):
		s.erase(ctx, userID, "updated")
		return
	case err != nil: // lỗi tạm thời: giữ nguyên, chu kỳ sau Atlassian sẽ báo lại
		s.d.Log.WarnContext(ctx, "jira profile refresh failed", "user_id", userID, "err", err)
		return
	}
	if err := s.d.Links.SetProfile(ctx, userID, me.DisplayName, now); err != nil {
		s.d.Log.WarnContext(ctx, "jira profile refresh failed", "user_id", userID, "err", err)
	}
}
