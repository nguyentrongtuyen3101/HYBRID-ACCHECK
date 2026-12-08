# Hệ thống biết đâu là xung đột, và là loại nào, bằng cách nào?

**Trả lời ngắn:** hệ thống **không học loại xung đột từ dữ liệu**. Dữ liệu chỉ dạy mô hình **đọc câu**: tách ra vai trò,
hành động, tài nguyên, hiệu lực, phạm vi, điều kiện. Sau đó **bộ luật** so từng trường đó với dòng ma trận phân quyền
tương ứng, và loại xung đột chính là **trường nào bị lệch**.

Toàn bộ ví dụ trong tài liệu này đã được chạy thật trên ml-service (model_version `rule-based+all-MiniLM-L6-v2`).
Kết quả, điểm số và câu giải thích ghi lại đúng như hệ thống in ra.

---

## 1. Dữ liệu được dùng vào việc gì

| Loại dữ liệu | File | Dùng để | Có dạy loại xung đột không? |
|---|---|---|---|
| Nhãn BIO trên từng từ | `data/processed/bio_token_labels.json` | dạy DeBERTa **tách thực thể**: từ nào là vai trò, hành động, tài nguyên… | **Không** |
| Nhãn xung đột của mỗi mẫu (`conflict_label`) | `data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json` | **chấm điểm**: so kết quả của hệ thống với đáp án để ra accuracy, F1 | **Không**, chỉ để kiểm tra |
| Đánh giá của BA trên giao diện | xuất từ trang Quản trị | bổ sung dữ liệu có nhãn cho lần huấn luyện và đánh giá sau | Không trực tiếp |
| Từ điển thuật ngữ của dự án | bảng `terms` | thay từ đồng nghĩa bằng tên chuẩn trước khi phân tích ("Admin" = "Administrator") | Không |

Vì vậy, muốn hệ thống nhận thêm một loại xung đột mới thì **viết thêm luật**, không cần thu thêm dữ liệu. Ngược lại,
muốn hệ thống đọc câu tốt hơn (câu dài, câu không đúng khuôn "As a …") thì **cần thêm dữ liệu** để huấn luyện bước
trích xuất.

---

## 2. Ba bước dẫn tới kết luận

### Bước A. Đọc câu: biến User Story thành 6 trường

Mỗi câu (User Story và từng tiêu chí chấp nhận) được tách thành:

| Trường | Cách lấy (bộ trích xuất theo luật, đang chạy) | Ví dụ |
|---|---|---|
| Vai trò | mẫu câu "As a **X**, I want to …" hoặc "**X** can / may / should …" | *Sales Staff* |
| Hành động | động từ ngay sau "I want to"; quy về động từ chuẩn theo bảng đồng nghĩa (see → view, update → edit, remove → delete, add → create…) | *view* |
| Tài nguyên | cụm danh từ sau động từ, cắt bỏ mệnh đề mục đích ("so that…", "to …", "for …") | *Customers* |
| Hiệu lực | có "must not / cannot / can not / should not / may not / is not allowed to" → **Deny**, không có → **Allow** | *Allow* |
| Phạm vi | "assigned", "their own", "belongs to them" → **assigned**; "own" → **own**; "all", "any", "every" → **all**; không có → để trống | *assigned* |
| Điều kiện | bộ luật chưa tách được điều kiện (luôn để trống); DeBERTa có nhãn `CONDITION` riêng | — |

Câu nào không tách được đủ **vai trò + hành động + tài nguyên** thì bị bỏ qua, không đem đi so.

### Bước B. Tìm dòng ma trận tương ứng (căn chỉnh)

Với mỗi thực thể, hệ thống chấm điểm **từng dòng** ma trận rồi chọn dòng cao điểm nhất:

```
score = 0,35 × giống_nhau(vai trò) + 0,35 × giống_nhau(hành động) + 0,30 × giống_nhau(tài nguyên)
```

"Giống nhau" là độ tương đồng cosine giữa hai vector SBERT. Nhờ vậy *Sales Staff* vẫn khớp *Sales Employee*,
*Customers* vẫn khớp *customer*, dù chữ viết khác nhau.

- Điểm cao nhất **≥ 0,55**: coi là **đã tìm thấy** dòng tương ứng, chuyển sang bước C.
- Điểm cao nhất **< 0,55**: **không có dòng nào nói về quyền này** → xung đột **Missing Permission**.

### Bước C. So từng trường theo luật

Khi đã ghép được một dòng, bộ luật (`ml-service/accheck_ml/services/reasoner/symbolic_reasoner.py`) kiểm tra **từng
trường một**. Mỗi trường lệch sinh ra một xung đột, nên một cặp có thể sinh nhiều xung đột cùng lúc.

```mermaid
flowchart TD
    A[Thực thể từ User Story / AC] --> B{Đủ vai trò + hành động?}
    B -- không --> X[Bỏ qua]
    B -- có --> C{Điểm căn chỉnh ≥ 0,55?}
    C -- không --> M[Missing Permission · 0,90]
    C -- có --> D[So với dòng ma trận đã ghép]
    D --> E{Hiệu lực khác nhau?}
    E -- có --> E1[Effect Conflict · 0,95]
    D --> F{Cả hai có phạm vi<br/>và phạm vi khác nhau?}
    F -- có --> F1[Scope Conflict · 0,90]
    D --> G{Ma trận có điều kiện đáng kể<br/>mà story không nêu giống?}
    G -- có --> G1[Condition Conflict · 0,85]
    D --> H{Hành động khác nhau<br/>sau khi quy về từ chuẩn?}
    H -- có --> H1[Action Conflict · 0,88]
    E1 & F1 & G1 & H1 & M --> Z[Danh sách xung đột]
    D -. không trường nào lệch, ở mọi thực thể .-> N[Normal · 0,95]
```

Con số sau tên mỗi loại là **độ tin cậy gán sẵn cho luật đó**, không phải xác suất do mô hình tính. Luật càng rõ ràng
thì độ tin cậy càng cao: Allow/Deny ngược nhau là 0,95, còn điều kiện dễ nhầm hơn nên chỉ 0,85.

---

## 3. Bảng luật chi tiết

| Loại | Điều kiện kích hoạt (đúng như trong mã) | Bằng chứng ghi lại |
|---|---|---|
| **Missing Permission** | không dòng ma trận nào đạt điểm căn chỉnh ≥ 0,55 | `vai trò | hành động | tài nguyên` từ story; phía ma trận để trống |
| **Effect Conflict** | hiệu lực của story ≠ hiệu lực của dòng ma trận (Allow ↔ Deny) | hai giá trị hiệu lực |
| **Scope Conflict** | story **và** ma trận đều có phạm vi, và hai phạm vi khác nhau (không phân biệt hoa thường) | hai giá trị phạm vi |
| **Condition Conflict** | dòng ma trận có điều kiện **đáng kể**, và điều kiện của story khác điều kiện đó. Điều kiện "tầm thường" như *logged in, login, authenticated, signed in, session* được bỏ qua. | điều kiện của ma trận (và của story nếu có) |
| **Action Conflict** | sau khi lấy từ đầu tiên và quy về động từ chuẩn, hành động của story ≠ hành động của ma trận | hai hành động |
| **Normal** | không thực thể nào sinh xung đột | — |

Bảng đồng nghĩa hành động (trích): *see, access, find, check, monitor, look, read* → **view**;
*modify, update, set, maintain, customise* → **edit**; *add, generate, register, build* → **create**;
*remove, cancel* → **delete**; *grant, confirm, authorise* → **approve**; *release* → **publish**;
*download* → **export**.

---

## 4. Ví dụ chạy thật cho từng loại

| # | User Story | Dòng ma trận | Trích xuất được | Điểm căn chỉnh | Kết quả |
|---|---|---|---|---|---|
| 1 | As a sales staff, I want to view assigned customers. | Sales Employee · view · customer · Allow · **assigned** | Sales Staff · view · Customers · Allow · assigned | 0,896 | **Normal** |
| 2 | As an editor, I want to publish articles. | Admin · delete · user · Allow | Editor · publish · Articles · Allow | **0,346** (< 0,55) | **Missing Permission** |
| 3 | As a staff, I want to view orders. | Staff · view · order · **Deny** | Staff · view · Orders · **Allow** | 0,964 | **Effect Conflict** |
| 4 | As a sales staff, I want to view assigned customers. | Sales Employee · view · customer · Allow · **all** | … · scope **assigned** | 0,896 | **Scope Conflict** |
| 5 | As a manager, I want to approve orders. | Manager · approve · order · Allow · điều kiện *order total under 10,000,000 VND* | Manager · approve · Orders · (không có điều kiện) | 0,964 | **Condition Conflict** |
| 6 | As an editor, I want to publish articles. | Editor · **draft** · article · Allow | Editor · **publish** · Articles | 0,724 | **Action Conflict** |
| 7 | As a customer, I want to **see** my orders. | Customer · **view** · order · Allow | Customer · view · My Orders | 0,935 | **Normal** (see = view) |

Câu giải thích hệ thống in ra:

| # | Giải thích |
|---|---|
| 1 | Không phát hiện xung đột. Yêu cầu phân quyền nhất quán. |
| 2 | US/AC yêu cầu quyền 'publish' trên 'Articles' cho role 'Editor' nhưng không tìm thấy dòng tương ứng trong Permission Matrix. |
| 3 | Effect conflict: US/AC yêu cầu Allow nhưng Permission Matrix cấp Deny. |
| 4 | Scope conflict: US/AC yêu cầu scope 'assigned' nhưng Permission Matrix cấp scope 'all'. |
| 5 | Condition conflict: Permission Matrix yêu cầu điều kiện 'order total under 10,000,000 VND' nhưng US/AC không đề cập điều kiện này. |
| 6 | Action conflict: US/AC yêu cầu action 'publish' nhưng PM cấp 'draft'. |
| 7 | Không phát hiện xung đột. Yêu cầu phân quyền nhất quán. |

**Đọc kỹ hai ca dễ nhầm:**

- **Ca 2 và ca 6 cùng một story**, nhưng ra hai loại khác nhau, vì **ma trận khác nhau**.
  - Ca 2: ma trận không có dòng nào về *editor* và *article*, điểm chỉ 0,346, nên là **thiếu quyền**.
  - Ca 6: có dòng *Editor · draft · article*, vai trò và tài nguyên giống nên điểm vẫn đạt 0,724 và được ghép. Chỉ
    hành động lệch (*publish* ≠ *draft*), nên là **xung đột hành động**.
- **Ca 7:** story viết *see*, ma trận viết *view*. Bảng đồng nghĩa quy *see* về *view*, nên không báo xung đột nhầm.

---

## 5. Câu hỏi hay gặp

**"Sao không cho mô hình học luôn loại xung đột?"**
Vì cần kết luận ổn định và giải thích được. Mô hình phân loại trực tiếp có thể đổi kết quả khi đổi phiên bản, và không
nói được *trường nào* lệch. Luật thì luôn chỉ ra đúng trường lệch kèm bằng chứng hai phía. Ngoài ra dữ liệu có nhãn
xung đột chỉ có 200 mẫu, quá ít để mô hình tự học 6 lớp một cách tin cậy.

**"Vậy nhãn xung đột trong dataset để làm gì?"**
Để **chấm điểm**. Lệnh `accheck-ml-eval` chạy toàn bộ pipeline trên 200 mẫu, so loại xung đột hệ thống đưa ra với
`conflict_label`, rồi in ma trận nhầm lẫn, precision, recall, F1 từng loại, macro-F1 và accuracy.

**"Một story có nhiều xung đột được không?"**
Được. Một cặp (thực thể, dòng ma trận) có thể lệch cả hiệu lực lẫn phạm vi, sinh hai xung đột. Một story có nhiều tiêu
chí chấp nhận cũng sinh nhiều thực thể, mỗi thực thể được so riêng.

**"Khi nào hệ thống báo nhầm?"**

- **Đọc câu sai** ở bước A: câu không đúng khuôn, tài nguyên bị cắt sai.
- **Ghép nhầm dòng** ở bước B: hai dòng ma trận gần nghĩa nhau, hoặc điểm sát ngưỡng 0,55.
- **Ma trận có điều kiện đáng kể**: bộ trích xuất theo luật chưa đọc được điều kiện trong story, nên dễ báo Condition
  Conflict thừa.

Khi gặp các trường hợp này, BA đánh dấu "Báo nhầm"; lần chạy sau hệ thống không báo lại. Các đánh giá đó được xuất
thành dữ liệu để cải thiện bước trích xuất.

**"Muốn thêm một loại xung đột mới thì làm gì?"**
Không cần huấn luyện lại mô hình, chỉ cần sửa 4 chỗ:

1. **ml-service:** thêm một nhánh luật trong `symbolic_reasoner.py` (so trường nào, điều kiện gì, độ tin cậy bao
   nhiêu, câu giải thích ra sao) và thêm giá trị vào enum `ConflictType`.
2. **api-service:** thêm migration bổ sung giá trị mới cho kiểu ENUM `conflict_type` của PostgreSQL.
3. **web-app:** thêm bản dịch tên loại trong 3 file `vi.json`, `en.json`, `ja.json` (mục `enums.conflictType`).
4. **notification-service:** thêm tên loại vào mẫu email giao xung đột (`templates.ts`).
