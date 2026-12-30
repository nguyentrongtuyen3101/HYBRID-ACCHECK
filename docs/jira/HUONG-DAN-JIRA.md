# Tích hợp Jira: cài đặt và cách dùng

ReqSentinel có thể đẩy một xung đột lên Jira thành một issue, rồi giữ issue đó khớp với những gì thành viên làm trên ReqSentinel.

**Điểm chính: không có tài khoản Jira dùng chung.** Mỗi thành viên tự bấm **Kết nối Jira** trong trang dự án và đăng nhập bằng tài khoản Atlassian của chính mình. Từ đó, mỗi khi người này làm gì trên một xung đột đã gắn Jira, ReqSentinel làm lại việc đó trên Jira **bằng tài khoản của chính họ**. Vì vậy lịch sử (History) của issue trên Jira ghi đúng tên người làm, giống như họ tự vào Jira làm.

**Phải kết nối bằng tài khoản Atlassian cùng email.** Đang đăng nhập ReqSentinel bằng `a@gmail.com` thì phải kết nối Jira bằng tài khoản Atlassian `a@gmail.com`. Chọn tài khoản Atlassian khác email thì bị từ chối (`jira_email_mismatch`, màn hình ghi rõ email cần dùng); tài khoản Atlassian ẩn email thì cũng bị từ chối (`jira_email_hidden`). Chưa có tài khoản Atlassian với email đó thì đăng ký ở bước đăng nhập Atlassian. Lúc bấm **Kết nối Jira**, ReqSentinel dùng tài khoản hệ thống mời email đó vào site Jira (Atlassian gửi thư mời nếu chưa có tài khoản), nên không ai phải vào Jira để cấp quyền tay.

**Tài khoản hệ thống = quản trị viên ReqSentinel đã kết nối Jira.** Quản trị viên vào **Quản trị → Tài khoản Jira hệ thống → Kết nối Jira**, đăng nhập bằng tài khoản Atlassian quản trị site (cùng email với tài khoản quản trị ReqSentinel). Tài khoản này chỉ làm việc của hệ thống: mời người vào site, tạo project Jira (người tạo dự án vẫn là lead), cài 7 trạng thái, thêm / gỡ người khỏi vai trò project, tắt email Jira. Mọi thao tác của người dùng (tạo issue, đổi trạng thái, giao việc, bình luận) vẫn dùng tài khoản của chính người đó. Tài khoản hệ thống không bị đưa vào thành viên dự án. Chưa có tài khoản hệ thống thì các việc trên thử bằng tài khoản chủ dự án (phải là quản trị Jira mới được).

**Trạng thái giống Jira, khớp 1-1.** Xung đột và task dùng chung 7 trạng thái: **To Do, In Progress, Pending, Review, Reopened, Done, Cancel**. Đang xử lý (To Do, In Progress, Pending, Review, Reopened) thì chuyển được sang mọi trạng thái khác; đã đóng (Done, Cancel) thì chỉ mở lại bằng **Reopened**. Mỗi project Jira đang gắn được tài khoản hệ thống cài workflow có đúng 7 trạng thái này và cùng luật chuyển (trạng thái nào site chưa có thì tạo mới; trạng thái thừa như Backlog, Selected for Development bị bỏ, issue đang ở đó được dời sang trạng thái cùng nhóm: To Do / In Progress / Done). Dữ liệu cũ được đổi: Đang mở → To Do, Đã ghi nhận → In Progress, Đã xử lý → Done, Báo nhầm → Cancel.

**Khi máy chủ đã bật Jira, Jira là bắt buộc:**

- **Phải kết nối Jira mới được thao tác.** Người chưa kết nối chỉ **xem** được dự án (đọc user story, ma trận, xung đột, báo cáo). Mọi việc khác (sửa nội dung, chạy phân tích, xử lý / bình luận xung đột, mời người, cài đặt) bị chặn với lỗi `jira_connect_required`; trang dự án hiện thanh nhắc kèm nút **Kết nối Jira**. Riêng việc **tự rời dự án** vẫn làm được.
- **Mọi dự án đều gắn với một project Jira.** Tạo dự án mới thì luôn tạo kèm project Jira (người tạo phải đã kết nối Jira và có quyền tạo project trên Jira). Jira từ chối thì dự án **không** được tạo, màn hình báo lý do.
- **Không gỡ gắn được**, chỉ đổi sang project Jira khác (`jira_project_required`). Một project Jira chỉ gắn với **một** dự án (`jira_project_in_use`), vì hai dự án cùng gắn một project Jira thì đồng bộ thành viên của hai bên sẽ gỡ người của nhau.
- **Dự án cũ chưa gắn Jira** bị khoá phần nội dung (`project_jira_required`): chỉ còn xem, quản lý thành viên, và cho chủ dự án vào **Cài đặt → Jira** để gắn project có sẵn hoặc **Tạo project Jira mới**. Gắn xong là thao tác lại bình thường.
- Admin hệ thống cũng theo luật này khi thao tác trong dự án. Trang quản trị (người dùng, nhật ký) không bị ảnh hưởng.

| Thao tác trên ReqSentinel | Việc ReqSentinel làm trên Jira (bằng tài khoản người thao tác) |
|---|---|
| Bấm "Đẩy lên Jira" | Mở hộp thoại tạo issue: chọn loại issue (Task, Bug, Sub-task… lấy từ project Jira; chọn Sub-task thì nhập issue cha), sửa tiêu đề / mô tả (đã điền sẵn giải thích, bằng chứng, link quay về ReqSentinel), độ ưu tiên, người nhận, ngày bắt đầu, hạn, ước lượng (vd `2h`, `1d 4h`). Bấm **Tạo issue** thì tạo issue trong project Jira đã gắn, nhãn `reqsentinel`, rồi gắn với xung đột |
| Bấm "Mở issue" (xung đột đã gắn Jira) hoặc mở một dòng ở tab con **Task** | Mở màn issue Jira giống Jira: chuyển trạng thái theo workflow Jira, sửa tiêu đề / người nhận / độ ưu tiên / ngày bắt đầu / hạn / ước lượng (bấm **Lưu thay đổi**), sửa mô tả bằng trình soạn có định dạng (đậm, nghiêng, danh sách, code, link…), tạo subtask, bình luận có định dạng. Mỗi thay đổi ghi thẳng lên Jira; issue gắn xung đột thì xung đột được đồng bộ ngay (người xử lý, bình luận hiện trong Hoạt động với tên ReqSentinel của người làm) |
| Tab Xung đột → tab con **Task** → **Tạo task** | Tạo issue riêng (không gắn xung đột) trong project Jira của dự án. Tab Task liệt kê mọi issue của project Jira trừ issue đã gắn xung đột, đọc thẳng từ Jira (không lưu bản sao) |
| Gắn issue có sẵn (vd `RS-12`) | Kiểm tra issue tồn tại rồi gắn, không tạo mới |
| Bình luận | Thêm bình luận vào issue |
| Đổi trạng thái | Chuyển issue sang trạng thái cùng tên (Pending → Pending, Cancel → Cancel…). Workflow chưa có trạng thái đó thì chuyển theo nhóm (To Do / In Progress / Done) |
| Giao cho người khác | Gán issue cho tài khoản Jira của người được giao (người đó phải đã kết nối Jira) |
| Bỏ giao | Bỏ người được gán trên Jira |
| Chạy lại phân tích: xung đột không còn → hệ thống tự chuyển "Done" | Chuyển issue sang Done, kèm bình luận "ReqSentinel: lần chạy phân tích mới không còn phát hiện xung đột này…" |
| Chạy lại phân tích: xung đột đã Done lại xuất hiện → hệ thống chuyển "Reopened" (Cancel thì giữ nguyên) | Chuyển issue sang Reopened, kèm bình luận "ReqSentinel: lần chạy phân tích mới phát hiện lại xung đột này…" |
| Bật **Tự đẩy xung đột mới lên Jira** (Cài đặt → Jira, mặc định tắt) | Sau mỗi lần chạy phân tích, mỗi xung đột **mới phát hiện** được tạo issue Jira luôn, không cần bấm "Đẩy lên Jira". Xung đột cũ chưa đẩy thì vẫn đẩy tay |
| Xoá user story | Các issue Jira của xung đột thuộc user story đó được chuyển sang Done, kèm bình luận "ReqSentinel: user story của xung đột này đã bị xoá…" |

Trong hộp thoại, **người nhận** chỉ gồm owner / editor đã kết nối Jira (người xem không xử lý được xung đột). Trường nào màn hình tạo issue của project Jira không có (vd project tắt time tracking thì không có ước lượng; Sub-task thường không có ngày bắt đầu) thì ReqSentinel bỏ qua trường đó thay vì để Jira từ chối cả issue.

Ba việc tự động ở cuối bảng (tự đóng / mở lại, tự đẩy, đóng khi xoá user story) chạy bằng tài khoản Jira của **người bấm chạy phân tích / xoá**; nếu người đó không còn kết nối thì dùng tài khoản của người tạo dự án, rồi tới các owner khác đã kết nối. Bình luận tự động được ghi nhận nên đồng bộ ngược không kéo nó về thành bình luận mới. Lỗi Jira ở các việc này chỉ ghi log, kết quả phân tích vẫn được lưu.

**Email do ReqSentinel gửi, Jira không gửi.** Khi xung đột được giao, đổi trạng thái hoặc có bình luận (làm trên ReqSentinel hay trên Jira đều vậy), ReqSentinel gửi email cho người liên quan (người được giao và những người đã từng thao tác trên xung đột, trừ người vừa làm), theo ngôn ngữ của từng người. Nút trong email mở thẳng xung đột trên ReqSentinel, không mở Jira. Để không bị email hai lần, mỗi project Jira đang gắn được gán notification scheme rỗng tên **"ReqSentinel - no email"** (ReqSentinel tự tạo một lần trên site), nên Jira không gửi email nữa:

- Việc gán làm bằng tài khoản Jira của người tạo / owner dự án và cần quyền **quản trị Jira** (Jira admin). Không có quyền thì api-service ghi log `jira notification scheme not applied`, Jira vẫn gửi email như cũ, và cứ mỗi giờ thử lại.
- Dự án mới tạo được gán ngay; dự án gắn từ trước được gán ở lần đồng bộ thành viên đầu tiên sau khi api-service khởi động. Gán xong thì log `jira email notifications turned off`.
- Muốn Jira gửi email lại cho một project: vào Jira **Project settings → Notifications → Actions → Use a different scheme**, chọn **Default Notification Scheme**. Lần khởi động sau, ReqSentinel sẽ gán lại scheme rỗng, nên muốn tắt hẳn việc này thì phải sửa code (`silenceProject`).

**Xoá dự án** trên ReqSentinel **không** xoá project Jira và các issue trên đó (để không mất dữ liệu bên Jira). Muốn xoá thì vào Jira xoá tay.

**Chiều ngược lại, Jira → ReqSentinel, cũng có.** Ai sửa trực tiếp trên Jira thì ReqSentinel tự cập nhật theo:

| Sửa trên Jira | ReqSentinel cập nhật |
|---|---|
| Chuyển trạng thái | Trạng thái cùng tên (không áp luật chuyển của ReqSentinel, Jira quyết định). Tên lạ thì theo nhóm, giữ trạng thái hiện tại nếu cùng nhóm |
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
| Tạo dự án trên ReqSentinel (luôn kèm Jira) | ReqSentinel tạo project Jira (kiểu Kanban) bằng tài khoản Jira của người tạo, người đó làm trưởng dự án (lead), rồi gắn hai bên với nhau. Key tự sinh từ tên: "Quản lý thư viện" → `QLTV`; trùng thì `QLTV2`, `QLTV3`… |
| Tạo project trên Jira (người tạo làm lead, đã kết nối Jira với ReqSentinel) | Trong vòng một chu kỳ đồng bộ (mặc định 60 giây), ReqSentinel tạo dự án cùng tên, người đó làm người tạo / chủ sở hữu, và gắn sẵn với project Jira |

- Tạo project trên Jira cần quyền **quản trị Jira** (Jira admin). Không có quyền thì dự án không được tạo, màn hình báo lý do Jira từ chối; nhờ Jira admin cấp quyền hoặc tạo hộ.
- Mỗi project Jira chỉ được nhập **một lần**.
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

Người **chưa kết nối** Jira chỉ xem được (xem đầu tài liệu). Hệ thống không dùng tài khoản của người khác để làm thay thao tác của một người; chỉ các việc hệ thống tự làm (đồng bộ thành viên bù, tự đóng / mở lại, tự đẩy, đóng issue khi xoá user story) mới dùng tài khoản của người tạo / owner dự án.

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
2. **Chủ dự án (owner)**: dự án mới đã gắn sẵn Jira. Muốn đổi sang project Jira khác thì vào **Cài đặt → Jira**, chọn project rồi bấm Lưu. Dự án cũ chưa gắn thì chọn project có sẵn hoặc bấm **Tạo project Jira mới**. Thành viên đã kết nối Jira được đưa vào project Jira ngay theo vai trò. Cũng ở đây có ô **Tự đẩy xung đột mới lên Jira**.
3. **Owner hoặc editor**: mở một xung đột và bấm **Đẩy lên Jira (RS)**, điền hộp thoại rồi bấm **Tạo issue**. Nếu đã có issue sẵn trên Jira, gõ mã issue (vd `RS-12`) rồi bấm **Gắn issue có sẵn**.
4. Từ đó, ô **Người xử lý** và ô bình luận ở khung ngoài của xung đột được ẩn: bấm **Mở issue …** để giao việc, bình luận, sửa mô tả, tạo subtask ngay trong màn issue Jira (như Jira thật). Ô **Trạng thái** (dropdown có màu như Jira) vẫn giữ và được làm lại trên Jira bằng tài khoản người bấm.
4b. **Task không liên quan xung đột**: tab **Xung đột** có hai tab con **Xung đột** và **Task**. Ở tab **Task**, bấm **Tạo task** để tạo issue riêng, bấm một dòng để mở và sửa. Người được giao task (trừ khi tự giao cho mình) nhận thông báo và email; link trong email mở thẳng task trên ReqSentinel.
4c. **Tên hiển thị**: nơi nào có người Jira, ReqSentinel hiện tên trên ReqSentinel, kèm tên tài khoản Atlassian nếu khác, vd "Nguyễn Văn A (Jira: Req Sentinel)". Jira hiện tên của tài khoản Atlassian mà người đó dùng để kết nối; muốn Jira hiện đúng tên mình thì đổi tên hồ sơ Atlassian hoặc kết nối bằng tài khoản Atlassian cá nhân.
5. **Đã kết nối từ trước khi có đồng bộ thành viên**: bấm **Ngắt Jira** rồi **Kết nối Jira** lại một lần để cấp thêm các quyền mới (`manage:jira-project`, `report:personal-data`). Chưa kết nối lại thì phần gỡ người khỏi project Jira sẽ báo Jira từ chối.
6. **Ngắt kết nối**: bấm **Ngắt Jira** ở góc trên. Muốn thu hồi hẳn quyền đã cấp, vào <https://id.atlassian.com/manage-profile/apps> và gỡ ứng dụng ReqSentinel.

## 5. Giới hạn hiện tại

- Đồng bộ ngược đọc tối đa 100 bình luận và 100 thay đổi mới nhất của mỗi issue mỗi lần.
- Nếu trên Jira gán issue cho người chưa kết nối Jira với ReqSentinel, ReqSentinel không biết đó là ai nên giữ nguyên người xử lý.
- Bình luận đã sửa hoặc đã xoá trên Jira không được cập nhật lại.
- Cài workflow 7 trạng thái cần tài khoản hệ thống (hoặc chủ dự án) là quản trị Jira, và workflow của project phải sửa được (project company-managed tạo từ ReqSentinel thì được). Không cài được thì chỉ ghi log và thử lại sau 1 giờ; trong lúc đó trạng thái đồng bộ theo nhóm (vd Pending lên Jira thành In Progress). Workflow dùng chung cho nhiều project thì sửa một lần ảnh hưởng tất cả các project đó.
- Bình luận cũ có từ trước lúc đẩy lên Jira không được chép sang.
- Thêm / đổi / gỡ thành viên từ phía Jira không gửi thông báo trong app hay email cho người được đổi (chỉ ghi nhật ký).
- Xoá dự án không xoá project Jira (xem trên).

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
| Bắt buộc Jira: `Authorizer.JiraLinks` (chưa kết nối → `jira_connect_required`; dự án chưa gắn → `project_jira_required`) | `api-service/internal/app/access.go`, nối trong `cmd/server/main.go` |
| Hộp thoại tạo issue (`IssueForm`, `Push` với `JiraIssueInput`, `applyForm` bỏ trường không có trên màn hình tạo issue), `CreateSubtask`; khung Jira (`IssueInfo` đọc mô tả, subtask, bình luận) | `api-service/internal/app/jira/service.go`, `domain/jira.go`; giao diện `web-app/src/presentation/components/project/JiraIssueDialog.vue`, `ConflictDetail.vue` |
| Cùng email + tài khoản hệ thống: `Complete` so email `/myself` với email ReqSentinel, `Start` mời vào site (`InviteUser`), `systemUser` / `adminOr` (`Links.System`: quản trị viên đang hoạt động đã kết nối); cột `jira_links.email` | `api-service/internal/app/jira/service.go`, `adapter/postgres/jira.go`; migration `0008_jira_email.sql` |
| 7 trạng thái: luật chuyển `IssueStatus.CanTransitionTo`, ánh xạ tên Jira `JiraStatusIs` / `IssueStatusForJira`, `moveTo` (ưu tiên transition cùng tên, sau đó theo nhóm); cài workflow `ensureWorkflow` → `EnsureWorkflow` (đọc `POST /rest/api/3/workflows`, tạo trạng thái `POST /rest/api/3/statuses`, ghi `POST /rest/api/3/workflows/update`, scope `manage:jira-configuration`) | `api-service/internal/domain/issue.go`, `domain/jira.go`, `app/jira/workflow.go`, `adapter/jira/workflow.go`; migration `0009_issue_statuses.sql` |
| Tắt email Jira: notification scheme rỗng (`silenceProject`, `silentScheme`) | `api-service/internal/app/jira/notifications.go`; email thay thế do notification-service gửi (`conflict_status_changed`, `conflict_commented` trong `notification-service/src/infrastructure/mail/templates.ts`) |
| Tự đóng / mở lại, tự đẩy (`SyncRun`), đóng issue khi xoá user story (`CloseForDeletedStory`), bật tự đẩy (`SetAutoPush`); cột `projects.jira_auto_push` | `api-service/internal/app/jira/run_sync.go`, `app/analysis/service.go` (`jiraWork`), `app/requirements/service.go`; migration `0006_jira_auto_push.sql` |
| API | `PUT /api/v1/projects/{id}/jira/auto-push` (`{"enabled": true}`), `POST /api/v1/projects/{id}/jira` (tạo project Jira mới cho dự án có sẵn), `GET/DELETE /api/v1/jira/connection`, `POST /api/v1/jira/connect`, `POST /api/v1/jira/connect/complete`, `GET /api/v1/jira/projects`, `PUT /api/v1/projects/{id}/jira`, `GET/POST/DELETE /api/v1/projects/{id}/conflicts/{issueID}/jira` (POST nhận `{"fields": {"issue_type_id", "parent_key", "summary", "description", "priority_id", "assignee_id", "start_date", "due_date", "estimate"}}` hoặc `{"issue_key": "RS-12"}`), `GET /api/v1/projects/{id}/conflicts/{issueID}/jira/form`, `POST /api/v1/projects/{id}/conflicts/{issueID}/jira/subtasks`, `POST /api/v1/jira/webhook`; màn issue: `GET/POST /api/v1/projects/{id}/jira/issues` (danh sách / tạo task, `description_adf` là ADF), `GET /api/v1/projects/{id}/jira/form`, `GET/PATCH /api/v1/projects/{id}/jira/issues/{key}` (PATCH nhận `summary`, `description` (ADF), `priority_id`, `assignee_id`, `start_date`, `due_date`, `estimate`), `GET/POST …/issues/{key}/transitions` (`{"transition_id"}`), `GET/POST …/issues/{key}/comments` (`{"body": ADF}`) |
| Màn issue Jira (console): quyền xem/sửa theo vai trò, map tài khoản Jira → người dùng ReqSentinel, sự kiện `jira_task.assigned` / `jira_task.commented` | `api-service/internal/app/jira/console.go`, `adapter/http/handlers_jira_console.go`; giao diện `web-app/src/presentation/components/jira/` (`JiraIssueView.vue`, `JiraTasksTab.vue`, `AdfEditor.vue`, `AdfView.vue` dùng TipTap), chuyển ADF ↔ TipTap ở `web-app/src/domain/adf.js` |
| Giao diện | `web-app/src/application/jira.js`, `presentation/components/project/JiraConnectButton.vue`, `presentation/views/JiraCallbackView.vue`, tab Cài đặt, khung chi tiết xung đột |

Kết quả đồng bộ trả về trong trường `jira_sync` của `PATCH /conflicts/{id}`, `POST /conflicts/{id}/comments`, `POST /projects`, `PATCH /projects/{id}/members/{userID}` và `DELETE /projects/{id}/members/{userID}` (hai API thành viên nay trả `200 {"jira_sync": ...}` thay cho `204`):

- `{"status": "synced"}`: đã cập nhật lên Jira
- `{"status": "skipped", "reason": "jira_not_connected"}`: người thao tác chưa kết nối Jira (`jira_member_not_connected`: thành viên được đổi chưa kết nối)
- `{"status": "failed", "reason": "...", "message": "..."}`: Jira báo lỗi
- `null`: xung đột chưa gắn Jira, hoặc máy chủ không bật Jira
