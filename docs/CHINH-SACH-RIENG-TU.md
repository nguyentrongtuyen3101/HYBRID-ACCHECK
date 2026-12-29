# Chính sách quyền riêng tư của ReqSentinel

*Cập nhật: 30/12/2026*

ReqSentinel (HYBRID-ACCHECK) là công cụ phát hiện xung đột và thiếu sót trong yêu cầu phân quyền, làm trong khuôn khổ một đề tài nghiên cứu. Trang này nói ReqSentinel lấy dữ liệu gì của bạn, dùng để làm gì và bạn có quyền gì.

## Dữ liệu ReqSentinel lấy

- **Khi đăng nhập bằng Google:** mã định danh tài khoản Google, địa chỉ email (và việc email đó đã được Google xác minh hay chưa), họ tên. ReqSentinel chỉ xin quyền `openid`, `email`, `profile`; không đọc Gmail, Drive, danh bạ hay dữ liệu Google nào khác.
- **Khi kết nối Jira:** mã tài khoản Atlassian, tên hiển thị và token truy cập do Atlassian cấp. Token được mã hoá trước khi lưu.
- **Khi dùng hệ thống:** dữ liệu bạn nhập (dự án, user story, ma trận phân quyền, bình luận) và nhật ký thao tác (thời điểm, địa chỉ IP) để bảo mật và truy vết.

## Dùng để làm gì

- Đăng nhập và nhận ra bạn là ai.
- Ghi thao tác của bạn lên Jira bằng chính tài khoản Jira của bạn, khi bạn đã kết nối.
- Gửi thông báo trong ứng dụng và email liên quan tới dự án bạn tham gia.

ReqSentinel **không** bán, cho thuê hay chia sẻ dữ liệu của bạn cho bên thứ ba, không dùng cho quảng cáo, và không dùng dữ liệu nhận từ Google API để huấn luyện mô hình AI. Việc dùng dữ liệu nhận từ Google API tuân theo [Google API Services User Data Policy](https://developers.google.com/terms/api-services-user-data-policy), kể cả các yêu cầu Limited Use.

## Lưu trữ và xoá

- Dữ liệu được lưu trong cơ sở dữ liệu của hệ thống ReqSentinel.
- Bạn có thể ngắt kết nối Jira bất cứ lúc nào trong ứng dụng; kết nối và token Jira bị xoá ngay. Khi Atlassian báo tài khoản đã đóng, ReqSentinel tự xoá dữ liệu Jira của tài khoản đó.
- Muốn xoá tài khoản ReqSentinel hoặc hỏi về dữ liệu của mình, gửi email tới **reqsentinel@gmail.com**.
- Có thể thu hồi quyền đã cấp cho ReqSentinel tại <https://myaccount.google.com/permissions> (Google) và <https://id.atlassian.com/manage-profile/apps> (Atlassian).

## Liên hệ

reqsentinel@gmail.com

---

## Privacy Policy (English summary)

ReqSentinel signs you in with Google using only the `openid`, `email` and `profile` scopes, and stores your Google account ID, email address, email-verified flag and name to identify you. If you connect Jira, it stores your Atlassian account ID, display name and encrypted access tokens so that your actions are written to Jira under your own account. Data you enter and an activity log (time, IP address) are kept for security and auditing. ReqSentinel does not sell or share your data with third parties, does not use it for advertising, and does not use data from Google APIs to train AI models. Its use of information received from Google APIs adheres to the [Google API Services User Data Policy](https://developers.google.com/terms/api-services-user-data-policy), including the Limited Use requirements. You can disconnect Jira at any time, revoke access in your Google or Atlassian account settings, or email reqsentinel@gmail.com to delete your account or ask about your data.
