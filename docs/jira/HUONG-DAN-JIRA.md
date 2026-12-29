# Tích hợp Jira: cài đặt và cách dùng

ReqSentinel có thể đẩy một xung đột lên Jira thành một issue, rồi giữ issue đó khớp với những gì thành viên làm trên ReqSentinel.

**Điểm chính: không có tài khoản Jira dùng chung.** Mỗi thành viên tự bấm **Kết nối Jira** trong trang dự án và đăng nhập bằng tài khoản Atlassian của chính mình. Từ đó, mỗi khi người này làm gì trên một xung đột đã gắn Jira, ReqSentinel làm lại việc đó trên Jira **bằng tài khoản của chính họ**. Vì vậy lịch sử (History) của issue trên Jira ghi đúng tên người làm, giống như họ tự vào Jira làm.

| Thao tác trên ReqSentinel | Việc ReqSentinel làm trên Jira (bằng tài khoản người thao tác) |
|---|---|
| Bấm "Đẩy lên Jira" | Tạo issue mới (loại Bug, nếu không có thì Task) trong project Jira đã gắn: tiêu đề, giải thích, bằng chứng, link quay về ReqSentinel, nhãn `reqsentinel` |
| Gắn issue có sẵn (vd `RS-12`) | Kiểm tra issue tồn tại rồi gắn, không tạo mới |
| Bình luận | Thêm bình luận vào issue |
| Đổi trạng thái | Chuyển issue: Mở → To Do, Đã xác nhận → In Progress, Đã xử lý / Báo nhầm → Done |
| Giao cho người khác | Gán issue cho tài khoản Jira của người được giao (người đó phải đã kết nối Jira) |
| Bỏ giao | Bỏ người được gán trên Jira |

**Chiều ngược lại, Jira → ReqSentinel, cũng có.** Ai sửa trực tiếp trên Jira thì ReqSentinel tự cập nhật theo:

| Sửa trên Jira | ReqSentinel cập nhật |
|---|---|
| Chuyển sang To Do / In Progress / Done | Trạng thái thành Mở / Đã xác nhận / Đã xử lý. Nếu đang là "Báo nhầm" mà Jira Done thì giữ nguyên |
| Gán cho người khác | Đổi người xử lý, nếu người đó đã kết nối Jira và là owner/editor của dự án |
| Viết bình luận | Thêm bình luận vào xung đột |

Các hoạt động này có nhãn **"qua Jira"** và đứng tên người đã làm trên Jira. Nếu người đó chưa kết nối Jira với ReqSentinel, hoạt động ghi tên Jira của họ, kèm chữ "(Jira)". Thông báo trong app và email vẫn được gửi như khi thao tác trên ReqSentinel.

- Mặc định api-service đọc Jira **mỗi 60 giây** (`JIRA_SYNC_INTERVAL`). Cách này chạy được cả trên máy cá nhân, không cần địa chỉ công khai.
- Lần đọc này dùng tài khoản Jira của một thành viên đã kết nối (ưu tiên owner), và **chỉ để đọc**. Ghi lên Jira luôn dùng tài khoản của chính người thao tác.
- Khung chi tiết xung đột tự tải lại mỗi 20 giây.
- Muốn cập nhật ngay lập tức thì thêm webhook, xem mục 3b.

**Dự án cũng đồng bộ hai chiều:**

| Làm ở đâu | Kết quả |
|---|---|
| Tạo dự án trên ReqSentinel, để tích ô **"Tạo luôn dự án này trên Jira"** | ReqSentinel tạo project Jira (kiểu Kanban) bằng tài khoản Jira của người tạo, người đó làm trưởng dự án (lead), rồi gắn hai bên với nhau. Key tự sinh từ tên: "Quản lý thư viện" → `QLTV`; trùng thì `QLTV2`, `QLTV3`… |
| Tạo project trên Jira (người tạo làm lead, đã kết nối Jira với ReqSentinel) | Trong vòng một chu kỳ đồng bộ (mặc định 60 giây), ReqSentinel tạo dự án cùng tên, người đó làm người tạo / chủ sở hữu, và gắn sẵn với project Jira |

- Ô tích chỉ hiện khi bạn đã kết nối Jira. Tạo project trên Jira cần quyền **quản trị Jira** (Jira admin). Nếu không có quyền, dự án vẫn được tạo trên ReqSentinel và màn hình báo lý do Jira từ chối.
- Mỗi project Jira chỉ được nhập **một lần**. Gỡ gắn rồi cũng không bị nhập lại thành dự án mới.
- Các project Jira **đã có sẵn** lúc một người mới kết nối thì **không** bị nhập. Muốn dùng thì gắn tay ở **Cài đặt → Jira**.
- Project của người **chưa kết nối** Jira với ReqSentinel không được nhập, vì không biết giao cho ai.

**Thành viên cũng đồng bộ hai chiều** (với dự án đã gắn Jira). Vai trò hai bên tương ứng như sau:

| ReqSentinel | Vai trò trong project Jira |
|---|---|
| Chủ sở hữu (owner) | Administrators |
| Biên tập (editor) | Member (site cũ gọi là Developers) |
| Người xem (viewer) | Viewer (site cũ gọi là Users). Project không có vai trò này thì dùng vai trò của editor |

| Làm ở đâu | Kết quả |
|---|---|
| Trên ReqSentinel: nhận lời mời, đổi vai trò, gỡ người, tự rời dự án | Làm luôn trên Jira bằng tài khoản Jira của **người thao tác** (nhận lời mời thì dùng tài khoản của **người đã mời**). Lịch sử Jira ghi đúng tên người đó |
| Trên Jira: thêm người vào project, đổi vai trò, gỡ người | Trong vòng một chu kỳ đồng bộ (mặc định 60 giây), dự án trên ReqSentinel đổi theo. Nhật ký ghi là hệ thống, kèm `via: jira` |

- Chỉ đồng bộ người **đã kết nối Jira** với ReqSentinel, vì chỉ khi đó mới biết tài khoản Jira nào là ai. Người chưa kết nối vẫn là thành viên bình thường trên ReqSentinel; màn hình báo "chưa kết nối Jira nên project Jira chưa đổi". Khi họ kết nối, lần đồng bộ sau sẽ đưa họ vào Jira.
- Thêm, đổi, gỡ vai trò trên Jira cần quyền **quản trị project Jira** (nằm trong Administrators hoặc là Jira admin). Nếu người thao tác không có quyền này, thao tác vẫn được lưu trên ReqSentinel, màn hình báo lỗi Jira, và lần đồng bộ sau hệ thống làm lại bằng tài khoản Jira của **owner** dự án (ưu tiên người tạo).
- Luật của ReqSentinel vẫn giữ khi đổi từ Jira: **không gỡ được người tạo dự án**, không làm dự án mất owner cuối cùng, không thêm tài khoản đã bị khoá. Nếu trên Jira lỡ gỡ người tạo khỏi Administrators, ReqSentinel giữ nguyên và **trả người đó về Administrators** trên Jira.
- Người rời dự án hoặc bị hạ xuống viewer (từ bên nào cũng vậy) sẽ bị bỏ giao các xung đột đang giữ.
- Lần đầu thấy một người có mặt ở cả hai bên mà vai trò khác nhau, vai trò trên ReqSentinel được giữ và Jira đổi theo. Lần đồng bộ đầu không gỡ ai, chỉ thêm.
- Nhóm (group) trên Jira và các vai trò khác (vd `atlassian-addons-project-access`) không bị đụng tới.
- Mỗi người vẫn phải được mời vào **site** Jira trước (mục 1, bước 4). ReqSentinel chỉ thêm người vào project, không mời người vào site.

Người **chưa kết nối** Jira vẫn thao tác bình thường trên ReqSentinel. Chỉ phần Jira bị bỏ qua, và màn hình báo "Đã lưu, nhưng chưa cập nhật lên Jira". Hệ thống không bao giờ dùng tài khoản của người khác để làm thay.

---

## 1. Chuẩn bị Jira mới (làm một lần, bằng email của bạn)

> Dùng site và tài khoản Jira **mới**, không dùng chung với dự án NVIT.

1. Vào <https://www.atlassian.com/software/jira/free> và đăng ký bằng email của bạn (Gmail được).
   - Gói **Free**: tối đa 10 người dùng, không tốn phí.
   - Không cần tên miền riêng.
2. Khi được hỏi tên site, đặt tên, ví dụ `reqsentinel-nhom1`. Địa chỉ site sẽ là `https://reqsentinel-nhom1.atlassian.net`. Đây là giá trị cho biến `JIRA_SITE_URL`.
3. Tạo một project Jira, ví dụ tên **ReqSentinel**, key **RS**, kiểu Scrum hoặc Kanban đều được.
4. Mời các thành viên vào site: **Settings (bánh răng) → User management → Invite users**, nhập email của từng người.
   - Ai chưa được mời thì khi bấm "Kết nối Jira" sẽ gặp lỗi *"Tài khoản Atlassian này chưa được mời vào site Jira của dự án"*.

## 2. Tạo ứng dụng OAuth 2.0 (3LO) trên Atlassian

1. Vào <https://developer.atlassian.com/console/myapps/>, đăng nhập bằng chính tài khoản vừa tạo.
2. Chọn **Create → OAuth 2.0 integration**, đặt tên (vd `ReqSentinel`), đồng ý điều khoản rồi bấm Create.
3. Mục **Permissions**: ở dòng **Jira API**, bấm **Add**, rồi **Configure**. Bật các quyền (Classic scopes):
   - `read:jira-work`: đọc issue, project
   - `write:jira-work`: tạo issue, bình luận, chuyển trạng thái, gán người
   - `read:jira-user`: đọc tên và tài khoản người dùng
   - `manage:jira-configuration`: tạo project Jira khi tạo dự án trên ReqSentinel, thêm người vào vai trò project
   - `manage:jira-project`: gỡ người khỏi vai trò project

   Rồi ở dòng **Personal data reporting API**, bấm **Add**, **Configure**, **Edit Scopes**, bật `report:personal-data` và lưu (xem mục 5b).

   ReqSentinel tự xin thêm `offline_access` để giữ kết nối lâu dài, nên bạn không cần bật quyền này ở đây.
4. Mục **Authorization**: ở dòng **OAuth 2.0 (3LO)**, bấm **Configure** và điền **Callback URL**:
   - chạy dev (`npm run dev`): `http://localhost:5173/jira/callback`
   - chạy bằng Docker (`reqsentinel/up.sh`): `http://localhost:8080/jira/callback`

   Callback URL phải **trùng từng ký tự** với `JIRA_REDIRECT_URL`. Nếu để trống biến này, giá trị mặc định là `{WEB_URL}/jira/callback`.
5. Mục **Distribution**: bấm **Edit**, chọn **Sharing with anyone**, điền các ô bắt buộc (tên nhà cung cấp, link chính sách riêng tư; đồ án có thể dùng link repo hoặc trang giới thiệu).
   - **Does your app store personal data?** chọn **Yes**, vì ReqSentinel lưu accountId và tên Jira của người đã kết nối. Tích ô xác nhận đã làm **Personal Data Reporting API** (ReqSentinel đã có sẵn, xem mục 5b) rồi lưu.
   - Nếu không bật Sharing thì **chỉ chủ ứng dụng** kết nối được. Các thành viên khác sẽ bị Atlassian chặn ở trang đồng ý.
   - Server chỉ nhận site `JIRA_SITE_URL`, nên dù "Sharing with anyone", người kết nối bằng site Jira khác cũng bị từ chối.
6. Mục **Settings**: chép **Client ID** và **Secret**.

## 3. Điền cấu hình cho api-service

Mở file `.env`: `api-service/.env` khi chạy dev, hoặc `reqsentinel/.env` khi chạy Docker. Thêm các dòng sau:

```env
JIRA_SITE_URL=https://reqsentinel-nhom1.atlassian.net
JIRA_CLIENT_ID=<Client ID ở bước 2.6>
JIRA_CLIENT_SECRET=<Secret ở bước 2.6>
# để trống = {WEB_URL}/jira/callback
JIRA_REDIRECT_URL=
# khoá mã hoá token Jira trong DB, tạo bằng: openssl rand -base64 32
JIRA_TOKEN_KEY=<chuỗi base64 32 byte>
```

- **Không commit file `.env`**, và không dán Secret vào chat hay tài liệu.
- Token Jira của mỗi người được mã hoá AES-256-GCM bằng `JIRA_TOKEN_KEY` trước khi lưu vào bảng `jira_links`. Nếu đổi khoá này, mọi người phải kết nối lại.
- Để trống `JIRA_SITE_URL` thì tắt hẳn Jira: nút "Kết nối Jira" không hiện.

### 3b. (Tuỳ chọn) Webhook để cập nhật ngay lập tức

Jira chỉ gọi được tới địa chỉ **công khai**: máy chủ đã deploy, hoặc tunnel kiểu `cloudflared` / `ngrok` khi chạy trên máy cá nhân. Không có webhook thì vẫn đồng bộ theo chu kỳ ở trên.

1. Tạo một chuỗi bí mật: `openssl rand -hex 32`, rồi đặt `JIRA_WEBHOOK_SECRET=<chuỗi đó>` trong `.env`.
2. Trên Jira: **Settings (bánh răng) → System → WebHooks → Create a WebHook**.
   - URL: `https://<địa-chỉ-công-khai>/api/v1/jira/webhook`
   - Secret: chuỗi ở bước 1
   - Events: Issue *updated*; Comment *created*, *updated*; Project *created* (để nhập dự án mới ngay)
   - JQL (khuyên dùng): `project = RS`
3. ReqSentinel kiểm tra chữ ký `X-Hub-Signature` bằng secret này. Webhook chỉ là tín hiệu "issue X vừa đổi": dữ liệu vẫn được đọc lại từ Jira, không tin nội dung webhook gửi tới.

Khởi động lại api-service. Bảng `jira_links` và các cột Jira mới do migration `0005_jira.sql` tự tạo khi chạy.

## 4. Cách dùng

1. **Mỗi thành viên**: mở dự án, bấm **Kết nối Jira** ở góc trên, đăng nhập Atlassian và bấm **Accept**. Sau đó góc trên hiện "Jira: <tên của bạn>". Ở tab **Thành viên**, ai đã kết nối có nhãn "Đã kết nối Jira".
2. **Chủ dự án (owner)**: vào **Cài đặt → Jira**, chọn project Jira có sẵn (vd *ReqSentinel (RS)*) rồi bấm Lưu, hoặc bấm **Tạo project Jira mới** để tạo project Jira cùng tên (mình làm lead) và gắn luôn. Thành viên đã kết nối Jira được đưa vào project Jira ngay theo vai trò.
3. **Owner hoặc editor**: mở một xung đột và bấm **Đẩy lên Jira (RS)**. Nếu đã có issue sẵn trên Jira, gõ mã issue (vd `RS-12`) rồi bấm **Gắn issue có sẵn**.
4. Từ đó, mỗi lần ai bình luận, đổi trạng thái hay giao việc, ReqSentinel làm lại trên Jira bằng tài khoản của chính người đó. Ô Jira trong xung đột hiện trạng thái hiện tại của issue trên Jira.
5. **Đã kết nối từ trước khi có đồng bộ thành viên**: bấm **Ngắt Jira** rồi **Kết nối Jira** lại một lần để cấp thêm các quyền mới (`manage:jira-project`, `report:personal-data`). Chưa kết nối lại thì phần gỡ người khỏi project Jira sẽ báo Jira từ chối.
6. **Ngắt kết nối**: bấm **Ngắt Jira** ở góc trên. Muốn thu hồi hẳn quyền đã cấp, vào <https://id.atlassian.com/manage-profile/apps> và gỡ ứng dụng ReqSentinel.

## 5. Giới hạn hiện tại

- Đồng bộ ngược đọc tối đa 100 bình luận và 100 thay đổi mới nhất của mỗi issue mỗi lần.
- Nếu trên Jira gán issue cho người chưa kết nối Jira với ReqSentinel, ReqSentinel không biết đó là ai nên giữ nguyên người xử lý.
- Bình luận đã sửa hoặc đã xoá trên Jira không được cập nhật lại.
- Chuyển trạng thái dựa vào nhóm trạng thái của Jira (To Do / In Progress / Done). Nếu workflow của project Jira không cho chuyển thẳng sang nhóm cần tới, ReqSentinel báo "cập nhật Jira lỗi", còn thao tác trên ReqSentinel vẫn được lưu.
- Bình luận cũ có từ trước lúc đẩy lên Jira không được chép sang.

## 5b. Báo cáo dữ liệu cá nhân cho Atlassian (tự động)

Atlassian bắt buộc app nào lưu accountId phải định kỳ báo các accountId đó (Personal Data Reporting API), để khi ai xoá tài khoản Atlassian thì app cũng xoá dữ liệu của họ. ReqSentinel tự làm việc này, không cần thao tác:

- Khoảng mỗi giờ api-service kiểm tra một lần. Tài khoản nào quá **7 ngày** chưa báo thì gửi `POST https://api.atlassian.com/app/report-accounts/`, mỗi lần tối đa 90 tài khoản, kèm thời điểm đọc dữ liệu.
- Atlassian báo **closed** (tài khoản đã đóng): xoá kết nối Jira của người đó, gồm accountId, tên và token. Audit log ghi `jira.data_erased`.
- Atlassian báo **updated** (đổi thông tin): đọc lại tên bằng token của chính người đó; token không còn dùng được thì xoá kết nối.
- Nếu Atlassian trả header `Cycle-Period`, chu kỳ đổi theo đó (tài liệu không nói đơn vị, ReqSentinel hiểu là giây).

## 6. Phần kỹ thuật (cho người đọc code)

| Thành phần | File |
|---|---|
| Bảng `jira_links`, cột `projects.jira_project_key`, `conflict_issues.jira_issue_key` | `api-service/internal/adapter/postgres/migrations/0005_jira.sql` |
| Kết nối từng người (state ký HMAC, mã hoá token, tự làm mới token), gắn project, đẩy issue, đồng bộ | `api-service/internal/app/jira/service.go` |
| Gọi OAuth và Jira REST v3 qua `api.atlassian.com/ex/jira/{cloudId}` | `api-service/internal/adapter/jira/client.go` |
| Móc đồng bộ vào đổi trạng thái, giao việc, bình luận; `ApplyExternal` ghi thay đổi từ Jira | `api-service/internal/app/conflicts/service.go` |
| Đồng bộ ngược: `PullAll` (chu kỳ), `PullKey` (webhook) | `api-service/internal/app/jira/service.go`, `adapter/worker/jira.go`, `adapter/http/handlers_jira.go` |
| Đồng bộ dự án: `CreateJiraProject`, `PullProjects`, sinh key `ProjectKeyFor`; bảng `jira_projects_seen` | `api-service/internal/app/jira/projects_sync.go`, `project_key.go`; `app/projects/service.go` (`Create`, `CreateFromJira`) |
| Đồng bộ thành viên: `SyncMember` (đẩy ngay), `PullMembers` (so ba phía: vai trò Jira, vai trò ReqSentinel, vai trò đã khớp lần trước trong bảng `jira_member_snapshot`); `ApplyJiraMembership` ghi thay đổi từ Jira theo luật dự án | `api-service/internal/app/jira/members_sync.go`; `app/projects/service.go` |
| Báo cáo dữ liệu cá nhân: `ReportPersonalData`, worker `RunJiraPrivacy` | `api-service/internal/app/jira/privacy.go`, `adapter/worker/jira.go` |
| API | `POST /api/v1/projects/{id}/jira` (tạo project Jira mới cho dự án có sẵn), `GET/DELETE /api/v1/jira/connection`, `POST /api/v1/jira/connect`, `POST /api/v1/jira/connect/complete`, `GET /api/v1/jira/projects`, `PUT /api/v1/projects/{id}/jira`, `GET/POST/DELETE /api/v1/projects/{id}/conflicts/{issueID}/jira`, `POST /api/v1/jira/webhook` |
| Giao diện | `web-app/src/application/jira.js`, `presentation/components/project/JiraConnectButton.vue`, `presentation/views/JiraCallbackView.vue`, tab Cài đặt, khung chi tiết xung đột |

Kết quả đồng bộ trả về trong trường `jira_sync` của `PATCH /conflicts/{id}`, `POST /conflicts/{id}/comments`, `POST /projects` (khi gửi `"create_jira": true`), `PATCH /projects/{id}/members/{userID}` và `DELETE /projects/{id}/members/{userID}` (hai API thành viên nay trả `200 {"jira_sync": ...}` thay cho `204`):

- `{"status": "synced"}`: đã cập nhật lên Jira
- `{"status": "skipped", "reason": "jira_not_connected"}`: người thao tác chưa kết nối Jira (`jira_member_not_connected`: thành viên được đổi chưa kết nối)
- `{"status": "failed", "reason": "...", "message": "..."}`: Jira báo lỗi
- `null`: xung đột / dự án chưa gắn Jira, hoặc tạo dự án không yêu cầu Jira
