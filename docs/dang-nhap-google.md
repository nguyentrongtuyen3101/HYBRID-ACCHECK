# Đăng nhập bằng Google: cài đặt và cách dùng

Trang đăng nhập có nút **Đăng nhập bằng Google**. Bấm vào thì trình duyệt chuyển sang trang chọn tài khoản Google, chọn xong thì quay về ReqSentinel và đã đăng nhập. Nút chỉ hiện khi máy chủ đã cấu hình Google (mục 2).

## 1. Ghép tài khoản

| Trường hợp | Kết quả |
|---|---|
| Tài khoản Google này đã từng đăng nhập ReqSentinel | Vào đúng tài khoản cũ, kể cả khi email Google đã đổi |
| Lần đầu, email Google (đã được Google xác minh) trùng email một tài khoản ReqSentinel | Vào tài khoản đó; từ đó tài khoản này gắn với tài khoản Google ấy |
| Lần đầu, chưa có tài khoản nào có email đó | Máy chủ cho tự đăng ký (`ALLOW_SIGNUP=true`) thì tạo tài khoản mới, tên lấy từ Google, **không có mật khẩu** (muốn có mật khẩu thì dùng "Quên mật khẩu"). Không cho tự đăng ký thì báo lỗi, nhờ admin tạo tài khoản trước |
| Tài khoản ReqSentinel đã gắn với một tài khoản Google **khác** | Từ chối (`google_account_mismatch`), tránh người khác chiếm tài khoản qua email trùng |
| Email Google chưa xác minh | Từ chối (`google_email_unverified`) |
| Tài khoản bị admin khoá | Từ chối như đăng nhập mật khẩu |

Đăng nhập Google và đăng nhập mật khẩu cho ra cùng một loại phiên; mọi quyền, kể cả luật bắt buộc kết nối Jira, giữ nguyên. Nhật ký ghi `auth.login` kèm `method: google` (tạo mới thì thêm `auth.register`).

## 1b. Ảnh đại diện

- Đăng nhập bằng Google thì ảnh Google được lưu làm ảnh đại diện (chỉ nhận địa chỉ `https`), cập nhật lại mỗi lần đăng nhập Google.
- Ai cũng tự tải ảnh riêng được ở trang **Hồ sơ → Đổi ảnh** (PNG, JPEG, GIF hoặc WebP, tối đa 2 MB, mỗi cạnh tối đa 4096 px). Ảnh tự tải được ưu tiên hơn ảnh Google; bấm **Bỏ ảnh** thì quay về ảnh Google (nếu có) hoặc chữ cái đầu của tên.
- Máy chủ kiểm tra nội dung tệp (không tin phần đuôi hay loại tệp trình duyệt gửi), nên tệp HTML / SVG đổi tên thành `.png` bị từ chối.
- Ảnh hiện ở góc trên, trang hồ sơ, tab Thành viên và trang quản trị người dùng.

## 2. Cài đặt (làm một lần)

1. Vào <https://console.cloud.google.com> bằng tài khoản Google của dự án (không dùng tài khoản công ty), tạo project mới, ví dụ `ReqSentinel`.
2. **Google Auth Platform → Branding / Audience** (màn hình đồng ý OAuth): kiểu người dùng **External**, tên ứng dụng `ReqSentinel`, email hỗ trợ là email của dự án. Chỉ cần các quyền mặc định `openid`, `email`, `profile` (không phải quyền nhạy cảm nên không cần Google duyệt). Khi còn ở chế độ **Testing**, chỉ những email có trong danh sách **Test users** đăng nhập được (tối đa 100). Muốn ai cũng đăng nhập được thì vào **Audience → Publish app**; project tạo mới bây giờ phải điền đủ **Application home page** và **Application privacy policy link** ở Branding (và thêm tên miền của hai link vào **Authorized domains**) thì nút này mới bấm được. Bản cài hiện tại dùng link repo GitHub làm trang chủ và [CHINH-SACH-RIENG-TU.md](CHINH-SACH-RIENG-TU.md) làm chính sách.
3. **Clients → Create client**, loại **Web application**, thêm **Authorized redirect URIs**:
   - `http://localhost:5173/auth/google/callback` (chạy web bằng `npm run dev`)
   - `http://localhost:8080/auth/google/callback` (chạy bằng docker compose)
   - triển khai thật thì thêm `https://<tên miền>/auth/google/callback`
4. Chép **Client ID** và **Client secret** vào file `.env` (không đưa lên git):

```env
GOOGLE_CLIENT_ID=xxxxxxxx.apps.googleusercontent.com
GOOGLE_CLIENT_SECRET=...
# để trống = {WEB_URL}/auth/google/callback; phải trùng một redirect URI ở bước 3
GOOGLE_REDIRECT_URL=
```

   Chạy bằng docker compose thì điền vào `reqsentinel/.env`; chạy api-service trực tiếp thì điền vào `api-service/.env`. Khởi động lại api-service. `GOOGLE_CLIENT_ID` để trống = tắt đăng nhập Google.

## 3. Phần kỹ thuật (cho người đọc code)

- Luồng OpenID Connect "authorization code": web gọi `POST /api/v1/auth/google/start`, nhận URL trang Google và `state`, giữ `state` trong sessionStorage rồi chuyển trang. Google quay về `/auth/google/callback?code=&state=`; web so `state` rồi gửi `POST /api/v1/auth/google/complete {code, state}`; api-service đổi code lấy access token ở `oauth2.googleapis.com/token`, đọc `openidconnect.googleapis.com/v1/userinfo`, trả phiên đăng nhập như `/auth/login`.
- `state` có chữ ký HMAC (khoá suy ra từ `JWT_SECRET`) và hạn 10 phút, nên không giả được.
- Tài khoản Google lưu ở cột `users.external_subject` dạng `google:<sub>`.
- `GET /api/v1/auth/google` trả `{"enabled": true|false}` để web biết có hiện nút không.

| Thành phần | File |
|---|---|
| Gọi Google | `api-service/internal/adapter/google/client.go` |
| Luật ghép tài khoản, state | `api-service/internal/app/auth/google.go` |
| Cấu hình | `api-service/internal/config/config.go` (`GOOGLE_*`) |
| API | `api-service/internal/adapter/http/handlers_auth.go` |
| Giao diện | `web-app/src/application/googleLogin.js`, `presentation/views/LoginView.vue`, `presentation/views/GoogleCallbackView.vue` |
| Ảnh đại diện: bảng `user_avatars`, cột `users.avatar_url` / `avatar_updated_at` | migration `api-service/internal/adapter/postgres/migrations/0007_user_avatar.sql`; kiểm tra ảnh `domain/avatar.go`; API `PUT/DELETE /api/v1/auth/me/avatar` (multipart, trường `file`), `GET /api/v1/users/{id}/avatar` (công khai, `nosniff`, CSP sandbox) trong `adapter/http/handlers_avatar.go`; giao diện `web-app/src/presentation/components/common/UserAvatar.vue`, `ProfileView.vue` |
