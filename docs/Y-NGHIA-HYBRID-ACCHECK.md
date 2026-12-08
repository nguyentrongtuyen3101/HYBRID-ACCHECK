# Ý nghĩa của Hybrid-ACCheck và liên hệ với đề tài

**Hybrid-ACCheck là "kiểm tra phân quyền bằng phương pháp lai":** học máy đọc hiểu câu chữ trong yêu cầu, luật tường minh
đưa ra kết luận có xung đột hay không. ReqSentinel là sản phẩm hoàn chỉnh xây quanh lõi đó.

Tên đề tài: **Xây dựng hệ thống Hybrid-ACCheck phát hiện xung đột và thiếu sót trong yêu cầu phân quyền.**

---

## 1. Giải nghĩa tên

| Phần | Viết đầy đủ | Nghĩa | Thể hiện trong hệ thống |
|---|---|---|---|
| **Hybrid** | Hybrid approach | phương pháp lai, kết hợp hai cách tiếp cận | học máy (DeBERTa, SBERT) + luật suy diễn (Symbolic Reasoner) |
| **AC** | Access Control | kiểm soát truy cập, tức phân quyền: ai được làm gì trên dữ liệu nào | đối tượng được kiểm tra là yêu cầu phân quyền |
| **Check** | Check | kiểm tra, đối chiếu | so User Story với ma trận phân quyền để tìm chỗ lệch |

Cách đọc: "hai-brít ây-xi chéc". Viết đúng là **Hybrid-ACCheck**: chữ AC viết hoa vì là viết tắt, chữ C của Check
cũng viết hoa.

---

## 2. Từng cụm trong tên đề tài nghĩa là gì

| Cụm trong tên đề tài | Nghĩa | Trong hệ thống |
|---|---|---|
| Xây dựng hệ thống | làm ra phần mềm chạy được, không chỉ một thuật toán | 4 dịch vụ: web-app, api-service, ml-service, notification-service |
| Hybrid-ACCheck | phương pháp kiểm tra phân quyền bằng cách lai | pipeline 6 bước trong ml-service (mục 4) |
| phát hiện | tự động tìm ra, không cần người dò tay | BA bấm "Chạy phân tích" cho 1 story hoặc cả dự án |
| xung đột | yêu cầu và ma trận **cùng nói về một quyền nhưng nói khác nhau** | Action, Effect, Scope, Condition Conflict |
| thiếu sót | **một bên có, bên kia không** | thiếu quyền (Missing Permission) và quyền cấp thừa (Allow không story nào dùng) |
| yêu cầu phân quyền | quy định ai được làm gì, nằm rải rác ở hai nơi | User Story + tiêu chí chấp nhận (văn bản) và ma trận phân quyền (bảng) |

---

## 3. Vì sao là "AC" (Access Control)

Phân quyền trả lời câu hỏi: **vai trò** nào được thực hiện **hành động** nào trên **tài nguyên** nào. Trong dự án thật,
thông tin này nằm ở hai chỗ:

- **User Story + tiêu chí chấp nhận**, viết bằng lời: *"Là nhân viên kinh doanh, tôi muốn xem khách hàng được giao cho
  mình."*
- **Ma trận phân quyền**, viết thành bảng. Mỗi dòng có 6 cột:

| Vai trò | Hành động | Tài nguyên | Hiệu lực | Phạm vi | Điều kiện |
|---|---|---|---|---|---|
| Sales Employee | view | customer | Allow | all | — |

Hai tài liệu do nhiều người viết, cập nhật vào những lúc khác nhau nên rất dễ lệch. Lệch phân quyền mà lọt tới lúc lập
trình sẽ thành lỗ hổng **Broken Access Control**, nhóm rủi ro đứng **số 1 trong OWASP Top 10 (2021)**. Bắt được lỗi
ngay ở khâu đặc tả rẻ hơn nhiều so với sửa sau khi đã triển khai.

---

## 4. Vì sao là "Hybrid" (lai)

### 4.1. Chia việc: học máy đọc hiểu, luật kết luận

Mỗi lần phân tích đều chạy **cả hai phần, theo thứ tự**:

| Bước | Việc | Ai làm | Loại |
|---|---|---|---|
| 1 | Trích xuất vai trò, hành động, tài nguyên, hiệu lực, phạm vi, điều kiện từ câu | DeBERTa (dự phòng: regex) | học máy |
| 2 | Biến từng thực thể thành vector để so nghĩa | SBERT | học máy |
| 3 | Ghép thực thể với dòng ma trận gần nghĩa nhất (ngưỡng 0,55) | công thức trọng số trên điểm SBERT | học máy + công thức |
| 4 | Dựng đồ thị vai trò → hành động → tài nguyên (ACRG) | networkx | cấu trúc |
| 5 | Quyết định có xung đột không, loại gì | Symbolic Reasoner | **luật** |
| 6 | Viết lời giải thích kèm bằng chứng hai phía | mẫu câu | **luật** |

Ví dụ dễ nhớ: **học máy là người đọc đề, luật là người chấm theo đáp án.**

### 4.2. Vì sao không dùng một cách duy nhất

| Hướng tiếp cận | Mạnh | Yếu |
|---|---|---|
| Chỉ dùng luật (regex, XACML, OPA) | kết quả rõ ràng, chạy lại ra y hệt | không hiểu được văn bản tự nhiên; "Sales Staff" và "Sales Employee" là hai chữ khác nhau với nó |
| Chỉ dùng học máy / mô hình ngôn ngữ lớn (LLM) | hiểu câu chữ linh hoạt | mỗi lần chạy có thể ra khác nhau, khó giải thích vì sao kết luận như vậy, phải gửi đặc tả ra dịch vụ ngoài |
| **Lai (Hybrid-ACCheck)** | hiểu được câu chữ **và** kết luận ổn định, giải thích được | phải xây cả hai phần, cần dữ liệu để huấn luyện bước trích xuất |

Kết luận ổn định là điều bắt buộc với hệ thống này. Một xung đột phải được nhận ra là **cùng một xung đột** qua nhiều
lần chạy thì mới tự đóng khi đã sửa và tự mở lại khi xuất hiện lại.

### 4.3. Hiểu lầm hay gặp: "lai" không có nghĩa là "DeBERTa hỏng thì dùng luật"

Đây là hai chuyện khác nhau:

- **Lai** = học máy và luật **luôn cùng chạy**, mỗi bên một việc (bảng 4.1).
- **Dự phòng** = chỉ trong **bước 1**: chưa có checkpoint DeBERTa, hoặc DeBERTa trả về thiếu vai trò, hành động hay tài
  nguyên, thì dùng regex để tách thực thể. Các bước còn lại không đổi.

| Bước | Có DeBERTa | Chưa có DeBERTa (hiện tại) |
|---|---|---|
| 1. Trích xuất | DeBERTa | regex |
| 2. So nghĩa | SBERT | SBERT |
| 3. Căn chỉnh | công thức trọng số | công thức trọng số |
| 4–6. Kết luận, giải thích | luật | luật |

Vì vậy, kể cả khi chưa có DeBERTa, hệ thống **vẫn là phương pháp lai**: SBERT vẫn là học máy, luật vẫn ra kết luận.

---

## 5. Vì sao là "Check": kiểm tra hai chiều

**Chiều 1: từ User Story sang ma trận.** Story cần gì, ma trận có cấp đúng không?

| Loại | Kiểu lỗi | Khi nào | Ví dụ |
|---|---|---|---|
| Missing Permission | thiếu sót | story cần một quyền nhưng ma trận không có dòng nào khớp | story: biên tập viên xuất bản bài viết; ma trận không có dòng nào cho biên tập viên với bài viết |
| Action Conflict | xung đột | cùng vai trò, tài nguyên nhưng khác hành động | story cần "publish", ma trận chỉ cấp "draft" |
| Effect Conflict | xung đột | story cần quyền nhưng ma trận đặt Deny | story: nhân viên xem đơn hàng; ma trận: Deny |
| Scope Conflict | xung đột | story giới hạn own/assigned nhưng ma trận cấp all | chỉ xem khách hàng được giao, ma trận cho xem toàn bộ |
| Condition Conflict | xung đột | ma trận gắn điều kiện mà story không nhắc | ma trận: chỉ duyệt đơn dưới 10 triệu |

**Chiều 2: từ ma trận ngược về User Story.** Ma trận có cấp thừa quyền nào không?
Báo cáo **độ phủ** liệt kê các dòng Allow mà không story nào dùng tới. Đây là quyền cấp thừa, cũng là một dạng
**thiếu sót** của đặc tả và là rủi ro bảo mật (vi phạm nguyên tắc quyền tối thiểu).

---

## 6. Một ví dụ đi qua toàn bộ pipeline

**Đầu vào**

- User Story: *"As a sales staff, I want to view assigned customers."*
- Ma trận có dòng: `Sales Employee | view | customer | Allow | all | —`

**Các bước**

1. **Trích xuất:** vai trò = *sales staff*, hành động = *view*, tài nguyên = *customers*, hiệu lực = Allow,
   phạm vi = *assigned* (từ chữ "assigned").
2. **So nghĩa (SBERT):** *sales staff* gần nghĩa *Sales Employee*, *customers* gần nghĩa *customer*, dù viết khác nhau.
   Nếu từ điển của dự án đã khai báo *sales staff* là đồng nghĩa của *Sales Employee*, api-service thay sẵn trước khi
   gửi sang ml-service.
3. **Căn chỉnh:** điểm `0,35·vai trò + 0,35·hành động + 0,30·tài nguyên` của dòng trên vượt ngưỡng 0,55, nên thực thể
   được ghép với dòng đó.
4. **ACRG:** dựng đồ thị *sales staff* → *view* → *customers*, nối với dòng ma trận đã ghép.
5. **Luật:** hiệu lực giống nhau (Allow = Allow), hành động giống nhau, ma trận không có điều kiện, nhưng phạm vi khác
   nhau (*assigned* ≠ *all*). Kết luận: **Scope Conflict**.
6. **Giải thích:** *"Scope conflict: US/AC yêu cầu scope 'assigned' nhưng Permission Matrix cấp scope 'all'."*,
   độ tin cậy 0,9, kèm bằng chứng trích từ story và từ dòng ma trận.

Ví dụ này đã chạy thật trên ml-service (model_version `rule-based+all-MiniLM-L6-v2`) và cho đúng kết quả trên.

**Kết quả trong ReqSentinel:** một issue Scope Conflict xuất hiện ở bảng xung đột. BA giao cho người xử lý (người đó
nhận email), sửa ma trận thành phạm vi *assigned*, chạy lại, và issue tự đóng.

---

## 7. Hybrid-ACCheck và ReqSentinel

| | Hybrid-ACCheck | ReqSentinel |
|---|---|---|
| Là gì | phương pháp, lõi phân tích | sản phẩm hoàn chỉnh |
| Phạm vi | pipeline 6 bước: trích xuất → so nghĩa → căn chỉnh → ACRG → luật → giải thích | lõi phân tích + giao diện, dự án và thành viên, theo dõi xung đột, phiên bản ma trận, báo cáo, thông báo, email |
| Thấy ở đâu | tên repo `HYBRID-ACCHECK`, gói Python `accheck-ml`, dataset `hybrid_accheck_dataset_…` | tên trên giao diện, email, tài liệu hướng dẫn |

Quan hệ giống động cơ và chiếc xe: Hybrid-ACCheck là động cơ, ReqSentinel là cả chiếc xe chạy được hằng ngày. Đề tài
đặt tên theo động cơ vì đó là phần đóng góp chính; phần sản phẩm giúp nhóm phân tích nghiệp vụ dùng được nó trong công
việc thật.

---

## 8. Trả lời mẫu khi hội đồng hỏi

**"Hybrid-ACCheck nghĩa là gì?"**
> Hybrid là phương pháp lai giữa học máy và luật, AC là Access Control (kiểm soát truy cập), Check là kiểm tra. Ghép
> lại là kiểm tra yêu cầu phân quyền bằng phương pháp lai.

**"Lai ở chỗ nào?"**
> Học máy, gồm DeBERTa và SBERT, đọc hiểu câu chữ trong User Story và so nghĩa với ma trận phân quyền. Còn việc kết
> luận có xung đột hay không do bộ luật tường minh quyết định, nên chạy lại luôn ra cùng kết quả và giải thích được.

**"Thế DeBERTa không chạy thì sao?"**
> Riêng bước trích xuất có bộ regex dự phòng. SBERT và bộ luật vẫn chạy như cũ, nên hệ thống vẫn là phương pháp lai.

**"Xung đột và thiếu sót khác nhau thế nào?"**
> Xung đột là hai bên cùng nói về một quyền nhưng nói khác nhau: khác hành động, hiệu lực, phạm vi hoặc điều kiện.
> Thiếu sót là một bên có mà bên kia không: story cần quyền nhưng ma trận thiếu, hoặc ma trận cấp quyền mà không story
> nào cần.

**"Sao đề tài tên Hybrid-ACCheck mà sản phẩm lại tên ReqSentinel?"**
> Hybrid-ACCheck là tên phương pháp và lõi phân tích, là đóng góp chính của đề tài. ReqSentinel là sản phẩm em xây
> quanh lõi đó, thêm quy trình làm việc nhóm để theo dõi và xử lý các xung đột tìm được.
