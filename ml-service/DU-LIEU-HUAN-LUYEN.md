# Dữ liệu huấn luyện ml-service: tạo, làm sạch, gán nhãn, huấn luyện từng bước

Tài liệu đi qua toàn bộ đường đi của dữ liệu, từ User Story thô tới mô hình DeBERTa đã huấn luyện. Mỗi bước gồm ba
phần: **mã nào làm**, **mã làm gì**, và **dữ liệu hiện tại đang có vấn đề gì, sửa thế nào**.

Mọi con số trong tài liệu lấy từ bản kiểm tra chạy trên chính các file trong repo, ngày 15/11/2026.

> Nhắc lại: chỉ **bước trích xuất thực thể (DeBERTa)** học từ dữ liệu. Loại xung đột do luật quyết định
> (xem [docs/CACH-PHAT-HIEN-XUNG-DOT.md](../docs/CACH-PHAT-HIEN-XUNG-DOT.md)). Vì vậy "dữ liệu huấn luyện" ở đây là các
> câu được gắn nhãn **từng từ**: từ nào là vai trò, hành động, tài nguyên, phạm vi, điều kiện, hiệu lực.

---

## 0. Bản đồ dữ liệu và mã

```mermaid
flowchart TD
    R1[data/raw/user_stories_ecommerce.json<br/>307 story] --> D
    R2[data/raw/user_stories_cms.json<br/>34 story] --> D
    FB[Dataset xuất từ trang Quản trị<br/>đánh giá của BA] -.-> D
    D[data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json<br/>200 mẫu: story + AC + ma trận + nhãn xung đột]
    D -->|accheck-ml-labels<br/>generate_bio_labels.py| B[data/processed/bio_token_labels.json<br/>300 câu gắn nhãn BIO]
    B -->|accheck-ml-train<br/>train_deberta_extractor.py| M[data/models/deberta-extractor/<br/>mô hình đã huấn luyện]
    D -->|accheck-ml-eval<br/>evaluate_dataset.py| E[Báo cáo: ma trận nhầm lẫn, F1, accuracy]
    M --> E
```

| Thành phần | Đường dẫn |
|---|---|
| Dữ liệu thô | `ml-service/data/raw/` |
| Dataset có nhãn, file BIO | `ml-service/data/processed/` |
| Mã sinh nhãn, huấn luyện, đánh giá | `ml-service/accheck_ml/training/` |
| Mã nạp mô hình khi chạy thật | `ml-service/accheck_ml/services/extractor/deberta_extractor.py` |
| Mô hình sau huấn luyện | `ml-service/data/models/deberta-extractor/` (chưa có) |

---

## Bước 1. Thu thập dữ liệu

### 1.1. Dữ liệu đang có

| File | Số câu | Trường | Tình trạng |
|---|---|---|---|
| `data/raw/user_stories_ecommerce.json` | 307 | `ID`, `Project`, `Connextra` (câu story), `Acceptance Criteria` | 106 câu không có AC, 9 câu trùng nhau, 6 câu không bắt đầu bằng "As a" |
| `data/raw/user_stories_cms.json` | 34 | `ID`, `Connextra` | không câu nào có AC |
| `data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json` | 200 | `id`, `source_id`, `user_story`, `acceptance_criteria`, `permission_matrix`, `conflict_label`, `notes`, `origin` | 76 mẫu từ nguồn `cruise-ac`, 124 mẫu tự xây dựng (`synthetic`) |

Dataset 200 mẫu không có script tạo trong repo. Cách đọc từng mẫu:

- `user_story`: câu story gốc, viết theo mẫu Connextra "As a …, I want to …, so that …".
- `permission_matrix`: **đúng 1 dòng** ma trận đi kèm (cả 200 mẫu).
- Mẫu xung đột được tạo bằng cách **sửa dòng ma trận** cho lệch với story: đổi Allow thành Deny, đổi phạm vi, thêm điều
  kiện, đổi hành động, hoặc đổi sang vai trò/tài nguyên khác. Story giữ nguyên.
- `conflict_label`: đáp án; `notes`: ghi chú vì sao gán nhãn đó.

Phân bố nhãn theo nguồn:

| Nhãn | synthetic | cruise-ac | Tổng |
|---|---|---|---|
| Normal | 85 | 53 | 138 |
| Effect Conflict | 9 | 7 | 16 |
| Action Conflict | 11 | 3 | 14 |
| Scope Conflict | 8 | 4 | 12 |
| Missing Permission | 5 | 5 | 10 |
| Condition Conflict | 6 | 4 | 10 |

### 1.2. Thu thập thêm dữ liệu

| Nguồn | Cách lấy | Lưu ý |
|---|---|---|
| **Đánh giá của BA trong hệ thống** | trang Quản trị → Xuất dataset (`GET /admin/dataset/export`) | file JSON **cùng định dạng** với dataset 200 mẫu, gộp thẳng được. Đây là nguồn tốt nhất vì là dữ liệu thật đã có người xác nhận. |
| User Story từ dự án thật của công ty | xin file Excel đặc tả, chuyển sang JSON | xóa thông tin khách hàng (tên công ty, tên người) trước khi đưa vào repo |
| Bộ dữ liệu công khai về User Story | tải về, giữ trường câu story và AC | ghi rõ nguồn trong `origin` để lọc khi đánh giá |
| Tự sinh theo mẫu (synthetic) | ghép mẫu câu với danh sách vai trò, hành động, tài nguyên | dùng để **bù loại hiếm** (câu phủ định, câu có điều kiện), không dùng thay dữ liệu thật |

Mỗi mẫu mới phải có đủ: `id` (không trùng), `source_id`, `user_story`, `acceptance_criteria` (có thể rỗng),
`permission_matrix`, `conflict_label`, `origin`.

---

## Bước 2. Làm sạch dataset

Chạy các kiểm tra dưới đây **trước khi sinh nhãn BIO**. Lỗi ở dataset sẽ thành lỗi nhãn ở bước sau.

### 2.1. Khoảng trắng và ký tự

**Hiện trạng:** 13 câu story có khoảng trắng thừa, ví dụ `"I want  to configure"` (2 dấu cách). 2 câu có ký tự ngoài
ASCII (`ä` trong từ tiếng Đức).

**Vì sao phải sửa:** regex của bộ sinh nhãn viết `I\s+want\s+to` nên vẫn khớp được, nhưng chuỗi tìm lại vị trí cụm từ
(`find_span_in_text`) phải khớp nguyên văn. Thừa dấu cách là nguồn gây lệch vị trí nhãn.

**Cách sửa:**

```python
import re, unicodedata

def clean_text(s: str) -> str:
    s = unicodedata.normalize("NFC", s)              # thống nhất cách mã hóa ký tự có dấu
    s = s.replace(" ", " ")                      # khoảng trắng không ngắt dòng → dấu cách thường
    s = re.sub(r"[‘’]", "'", s)             # dấu nháy cong → nháy thẳng
    s = re.sub(r"[“”]", '"', s)
    s = re.sub(r"\s+", " ", s).strip()                # gộp khoảng trắng, bỏ đầu cuối
    return s
```

Từ tiếng Đức (ví dụ *"Aktualisierungszyklus"*) giữ nguyên chữ, vì đã có phần dịch đi kèm trong ngoặc. Nếu câu **toàn
bộ** không phải tiếng Anh thì loại khỏi dataset, vì hệ thống chỉ hỗ trợ story tiếng Anh.

### 2.2. Trùng lặp

**Hiện trạng:** trong dataset có 2 cặp câu story giống hệt nhau (sau khi bỏ hoa thường và khoảng trắng):

| Câu | Mẫu |
|---|---|
| *As an administrator, I want to configure the possible shipping costs for the web shop.* | AC_011, AC_014 (đều Normal) |
| *As a B2B user I want to see net or gross values as configured for my customer.* | AC_033, AC_042 (đều Normal) |

Dữ liệu thô ecommerce có 9 câu trùng.

**Vì sao phải sửa:** câu trùng rơi vào cả tập huấn luyện lẫn tập kiểm định thì mô hình được "chấm bài đã học thuộc",
điểm kiểm định đẹp hơn thực tế.

**Cách sửa:** hai câu cùng nhãn và cùng ma trận thì xóa bớt một. Hai câu khác ma trận (một Normal, một xung đột) thì giữ
cả hai, nhưng ở bước chia dữ liệu phải **đặt chúng cùng một tập** (mục 4.4).

```python
from collections import defaultdict

def key(s): return re.sub(r"\s+", " ", s.strip().lower())

groups = defaultdict(list)
for item in dataset:
    groups[key(item["user_story"])].append(item)
dups = {k: v for k, v in groups.items() if len(v) > 1}
```

### 2.3. Câu không đúng khuôn

**Hiện trạng:** 30/200 câu story không khớp mẫu `As a …, I want to …` mà bộ sinh nhãn dùng. Nguyên nhân hay gặp:

| Kiểu | Ví dụ | Cách xử lý |
|---|---|---|
| Thiếu dấu phẩy sau vai trò | *As an administrator I want to use an HTML-Editor …* | sửa regex để dấu phẩy không bắt buộc (mục 3.4) |
| Động từ là cụm bị động | *As a user I would like to **be notified** when …* | gán nhãn tay: hành động = *be notified*, tài nguyên = *permission / video upload* |
| Câu không theo mẫu Connextra | *The system shall …* | gán nhãn tay, hoặc loại nếu không có vai trò |

### 2.4. Tiêu chí chấp nhận (AC)

**Hiện trạng:** 30 mẫu có AC, tổng 100 câu AC. Trong đó **64 câu AC không có thực thể nào**. AC thường mô tả giao diện
hay hành vi ("Display next to the texts", "The cover, the title … are displayed"), không phải câu phân quyền.

**Cách xử lý:** mặc định script huấn luyện **bỏ AC** (chỉ dùng story). Muốn dùng AC (`--include-ac`), phải lọc tay giữ
lại những câu AC thật sự nói về quyền, ví dụ *"Only the owner can delete the order"*.

### 2.5. Ma trận phân quyền và nhãn

| Kiểm tra | Hiện trạng | Đánh giá |
|---|---|---|
| Số dòng ma trận mỗi mẫu | 200/200 mẫu có đúng 1 dòng | đơn giản hơn thực tế (dự án thật có hàng chục dòng); nên bổ sung mẫu nhiều dòng để kiểm tra bước căn chỉnh |
| Hiệu lực | Allow 184, Deny 16 | khớp với 16 mẫu Effect Conflict |
| Phạm vi | trống 139, own 33, all 16, assigned 12 | |
| Điều kiện | 35 dòng có điều kiện | |
| Viết hoa/thường của vai trò | không có vai trò nào bị viết lệch | tốt |
| Mất cân bằng nhãn | Normal chiếm 69% | khi đánh giá phải xem **macro-F1** (trung bình đều các loại), không chỉ accuracy |

### 2.6. Kiểm tra nhãn có khớp dữ liệu không

Đọc lại từng mẫu xung đột và hỏi: "Áp luật vào thì có ra đúng nhãn này không?"

| Nhãn | Dấu hiệu phải thấy trong mẫu |
|---|---|
| Missing Permission | vai trò hoặc tài nguyên của dòng ma trận **khác hẳn** story |
| Effect Conflict | story không phủ định, ma trận là **Deny** (hoặc ngược lại) |
| Scope Conflict | story có từ phạm vi (assigned, own, all) và ma trận có phạm vi **khác** |
| Condition Conflict | ma trận có điều kiện không phải kiểu "logged in", story không nêu điều kiện đó |
| Action Conflict | vai trò, tài nguyên khớp; hành động **khác** (sau khi quy về từ chuẩn: see = view, update = edit…) |

Hiện trạng: không câu story nào trong 200 câu chứa từ phủ định, và chỉ 1 câu có dấu hiệu điều kiện (*when*). Mọi Effect
Conflict và Condition Conflict đều do **dòng ma trận** tạo ra. Điều này đúng với cách xây dataset, nhưng làm bước gán
nhãn BIO gần như không có ví dụ cho EFFECT và CONDITION (mục 3.5).

---

## Bước 3. Gán nhãn BIO

### 3.1. Lược đồ nhãn

Mỗi từ (token) nhận đúng một trong 13 nhãn:

| Nhãn | Nghĩa | Ví dụ |
|---|---|---|
| `O` | không thuộc thực thể nào | As, a, I, want, to |
| `B-ROLE` / `I-ROLE` | từ đầu / từ tiếp theo của **vai trò** | *sales* (B) *staff* (I) |
| `B-ACTION` / `I-ACTION` | **hành động** | *view* |
| `B-RESOURCE` / `I-RESOURCE` | **tài nguyên** | *assigned* … *customers* |
| `B-SCOPE` / `I-SCOPE` | **phạm vi** | *assigned*, *own*, *all* |
| `B-CONDITION` / `I-CONDITION` | **điều kiện** | *only if the order is under 10 million* |
| `B-EFFECT` / `I-EFFECT` | từ thể hiện **phủ định** (Deny) | *cannot*, *must not* |

Ví dụ một câu đã gắn nhãn:

```
As  a  sales   staff  ,  I  want  to  view      assigned  customers   .
O   O  B-ROLE  I-ROLE O  O  O     O   B-ACTION  B-SCOPE   B-RESOURCE  O
```

### 3.2. `generate_bio_labels.py` làm gì, từng bước

1. **Đọc** dataset 200 mẫu.
2. **Tách từ** (`simple_tokenize`): cắt theo khoảng trắng, tách dấu câu ở đầu/cuối thành token riêng, ghi lại vị trí ký
   tự bắt đầu và kết thúc của từng token.
3. **Tìm cụm thực thể bằng regex** (`extract_spans_from_user_story`):
   - Thử mẫu Connextra `As a <vai trò>, I want/need/would like to <hành động> <tài nguyên>`.
   - Không khớp thì thử mẫu đơn giản `<vai trò> can/may/shall … <hành động> <tài nguyên>`.
   - Tìm từ khóa phạm vi (assigned, own, all, any, every) và từ khóa phủ định (cannot, must not…).
4. **Đổi vị trí ký tự thành nhãn từng token** (`char_span_to_token_labels`): token nào chồng lên cụm thực thể thì gắn
   `B-` cho token đầu, `I-` cho các token sau.
5. **Mỗi câu AC thành một bản ghi riêng** (id dạng `AC_001_AC1`).
6. **Ghi** `bio_token_labels.json` gồm `label_list`, `num_records`, `records`. Mỗi bản ghi kèm `spans_debug` để xem lại
   cụm nào được gắn nhãn gì.

Kết quả hiện tại: 300 bản ghi (200 câu story + 100 câu AC).

| Nhãn | Số token (cả 300 câu) |
|---|---|
| O | 4729 |
| B-ROLE / I-ROLE | 178 / 151 |
| B-ACTION / I-ACTION | 173 / 0 |
| B-RESOURCE / I-RESOURCE | 164 / 527 |
| B-SCOPE / I-SCOPE | 74 / 0 |
| B-EFFECT / I-EFFECT | 3 / 1 |
| B-CONDITION / I-CONDITION | **0 / 0** |

> Nhãn này là **nhãn bạc** (silver label): do regex sinh tự động, không phải người gán. Mô hình học từ nhãn bạc sẽ học
> lại cả những chỗ regex sai. Bốn lỗi dưới đây là lý do phải làm sạch nhãn trước khi huấn luyện.

### 3.3. Lỗi 1: nhãn SCOPE gắn vào giữa một từ (26/74 nhãn SCOPE)

**Nguyên nhân:** từ khóa phạm vi được tìm bằng `text.lower().find(kw)`, tức tìm **chuỗi con**, không kiểm tra ranh giới
từ. Chữ *own* khớp cả trong sh**own**, d**own**load; chữ *all* khớp cả trong manu**all**y, f**all**back. Token chứa
chuỗi đó bị gắn `B-SCOPE`.

Ví dụ thật (mẫu AC_005):

```
… understand  the         price       shown    .
… I-RESOURCE  I-RESOURCE  I-RESOURCE  B-SCOPE  O      ← "shown" bị coi là phạm vi "own"
```

**Cách sửa** trong `extract_spans_from_user_story`: tìm theo ranh giới từ.

```python
for scope_label, kws in _SCOPE_WORDS.items():
    for kw in kws:
        m = re.search(rf"\b{re.escape(kw)}\b", text, re.IGNORECASE)
        if m:
            spans.append((m.start(), m.end(), "SCOPE"))
            break
```

Áp dụng tương tự cho từ khóa phủ định (EFFECT).

### 3.4. Lỗi 2: thiếu vai trò, hành động hoặc tài nguyên (44/200 câu story)

**Nguyên nhân:** mẫu regex đòi **dấu phẩy** sau vai trò và động từ một từ ngay sau "to". Ví dụ những câu không gắn được
nhãn nào:

- *As an administrator **I want** to use an HTML-Editor to format texts for Titles.* (thiếu dấu phẩy)
- *As an administrator I want to add "Aktualisierungszyklus" (update cycle) to Online-Products.*
- *As a user I would like to **be notified** when I have received a permission …* (động từ bị động)

**Cách sửa:**

1. Cho dấu phẩy là tùy chọn: `(?P<mid>,?\s*i\s+(?:want|need|would like)\s+to\s+)`.
2. Câu còn lại vẫn thiếu thì **gán nhãn tay** (mục 3.6). Không để câu thiếu thực thể lọt vào tập huấn luyện mà không
   sửa: script sẽ dạy mô hình rằng những từ đó là `O`.

### 3.5. Lỗi 3: tài nguyên quá dài (35 cụm dài hơn 6 từ)

**Nguyên nhân:** bộ trích xuất lúc chạy thật có cắt mệnh đề mục đích ("to …", "for …", "in order to", "so that",
"within the"…), nhưng bộ sinh nhãn thì **không**. Tài nguyên vì thế kéo dài hết câu:

| Cụm bị gắn RESOURCE | Tài nguyên đúng |
|---|---|
| *the discount granted to me in order to be able to understand the price* | *discount* |
| *related products on title detail pages for certain products* | *related products* |
| *able to register or log in to the site in order to access my customer data* | (sai cả động từ; hành động = *register / log in*) |

Hậu quả: mô hình học cách gắn tài nguyên rất dài. Lúc chạy thật, bước căn chỉnh SBERT so một cụm dài với tên tài nguyên
ngắn trong ma trận, điểm giảm, dễ báo nhầm Missing Permission.

**Cách sửa:** dùng chung biểu thức `_PURPOSE_BOUNDARY` của `rule_based_extractor.py` để cắt tài nguyên trước khi tìm vị
trí, bỏ mạo từ đầu cụm (*the, a, an, my*), rồi rà tay các cụm còn dài hơn 4 từ.

### 3.6. Lỗi 4: không có ví dụ cho CONDITION, gần như không có EFFECT

**Nguyên nhân:** bộ sinh nhãn **không có luật nào** gắn nhãn CONDITION. Câu story trong dataset cũng gần như không có
điều kiện hay phủ định (mục 2.6). Trong 168 câu được đem đi huấn luyện:

| Nhãn | Số token | Trọng số lớp script tự tính |
|---|---|---|
| B-CONDITION, I-CONDITION, B-EFFECT, I-EFFECT, I-ACTION, I-SCOPE | **0** | 20 (mức trần) |

Lớp có 0 ví dụ thì mô hình **không thể học**, dù trọng số cao tới đâu. Vì vậy DeBERTa huấn luyện trên dữ liệu hiện tại
sẽ không nhận ra điều kiện và phủ định.

**Cách sửa:** bổ sung câu có điều kiện và phủ định, gán nhãn tay. Mỗi loại nên có ít nhất 30–50 câu. Có thể sinh từ mẫu
rồi người đọc lại:

```
As a manager, I want to approve orders only if the total is under 10 million.
                                         └──────────── CONDITION ────────────┘
As a guest, I cannot delete products.
             └EFFECT┘
Sales staff must not export customer data.
            └EFFECT─┘
```

### 3.7. Gán nhãn tay: quy trình và quy ước

**Công cụ:** Label Studio hoặc doccano (miễn phí, chạy cục bộ). Nhập `bio_token_labels.json` dạng văn bản kèm nhãn có
sẵn (pre-annotation), người gán chỉ việc sửa chỗ sai. Làm vậy nhanh hơn gán từ đầu nhiều lần.

**Quy ước gán nhãn** (thống nhất trước khi gán, mọi người gán theo cùng một bản):

| Thực thể | Lấy gì | Không lấy |
|---|---|---|
| ROLE | danh từ chỉ người hoặc vai trò sau "As a / As an": *sales staff*, *administrator*, *B2B user* | mạo từ *a/an* |
| ACTION | động từ chính, kể cả cụm động từ: *view*, *log in*, *be notified* | *want to*, *would like to*, *be able to* |
| RESOURCE | danh từ chính chịu tác động: *customers*, *orders*, *shipping costs* | mạo từ, mệnh đề mục đích (*so that…*, *in order to…*), từ phạm vi |
| SCOPE | chỉ từ phạm vi: *assigned*, *own*, *all*, *any*, *every* | các từ chỉ chứa chuỗi đó (shown, manually) |
| CONDITION | cả mệnh đề điều kiện: *only if …*, *when …*, *unless …* | điều kiện đăng nhập (*when logged in*): hệ thống bỏ qua loại này |
| EFFECT | từ phủ định: *cannot*, *must not*, *should not*, *may not*, *is not allowed to* | *not* nằm trong cụm khác nghĩa (*not only…*) |

**Kiểm soát chất lượng:**

- Hai người gán độc lập cùng 20–30 câu, tính độ đồng thuận (Cohen's kappa). Dưới 0,8 thì họp lại thống nhất quy ước rồi
  mới gán tiếp.
- Mỗi câu phải có ít nhất ROLE + ACTION + RESOURCE. Thiếu thì sửa hoặc loại.
- Sau khi gán, chạy lại các kiểm tra của mục 3.3–3.6 (SCOPE giữa từ, tài nguyên quá dài, lớp không có ví dụ).

---

## Bước 4. Chuẩn bị tập huấn luyện (trong `train_deberta_extractor.py`)

### 4.1. Lọc bản ghi (`load_bio_records`)

- Bỏ bản ghi **toàn nhãn O** (không có thực thể nào).
- Mặc định bỏ bản ghi **AC** (id chứa `_AC`); bật `--include-ac` để dùng.
- Kết quả hiện tại: **168/300** bản ghi được giữ (toàn bộ là câu story). Trung bình 22,5 token mỗi câu, dài nhất
  51 token.

### 4.2. Khớp nhãn với tokenizer của DeBERTa (`align_labels_with_tokenizer`)

DeBERTa không đọc theo từ mà theo **mảnh từ** (subword, tokenizer SentencePiece). Một từ có thể bị cắt thành nhiều mảnh,
ví dụ *customers* → `▁custom` + `ers`. Nhãn được khớp lại như sau:

| Mảnh | Nhãn |
|---|---|
| token đặc biệt (`[CLS]`, `[SEP]`) | `-100`: bỏ qua khi tính mất mát |
| mảnh **đầu** của một từ | nhãn của từ đó |
| mảnh **tiếp theo** của cùng từ | nhãn `I-` cùng loại (B-RESOURCE thành I-RESOURCE) |

Câu dài hơn `--max-length` (128 mảnh) bị cắt. Câu dài nhất hiện có 51 token nên không câu nào bị cắt.

### 4.3. Trọng số lớp (`compute_class_weights`)

Nhãn `O` chiếm 71% số token. Không đặt trọng số thì mô hình đoán `O` cho mọi từ mà vẫn đạt độ chính xác cao. Công
thức: `trọng số = tổng token / (13 × số token của lớp)`, chặn trên ở 20.

| Nhãn | Số token (168 câu) | Trọng số |
|---|---|---|
| O | 2688 | 0,11 |
| B-ROLE | 163 | 1,79 |
| I-ROLE | 119 | 2,45 |
| B-ACTION | 156 | 1,87 |
| B-RESOURCE | 148 | 1,97 |
| I-RESOURCE | 462 | 0,63 |
| B-SCOPE | 49 | 5,94 |
| 6 lớp không có ví dụ | 0 | 20 (không có tác dụng vì không có ví dụ) |

### 4.4. Chia train / validation

**Hiện tại:** chia ngẫu nhiên theo **từng bản ghi**, 85% huấn luyện / 15% kiểm định, seed 42, tức khoảng 142 / 26 câu.

**Vấn đề:**

- Câu giống nhau có thể rơi vào cả hai tập (hiện có 1 cặp trong 168 câu).
- 26 câu kiểm định là quá ít: sai 1 câu đã đổi F1 vài phần trăm.

**Nên làm:**

1. **Chia theo nhóm:** gom các mẫu có cùng câu story (sau khi chuẩn hóa) vào một nhóm, chia theo nhóm. Cùng câu thì luôn
   cùng một tập.
2. **Giữ riêng một tập kiểm tra (test)** không bao giờ dùng để chọn checkpoint hay chỉnh tham số, ví dụ 70% huấn luyện /
   15% kiểm định / 15% kiểm tra.
3. **Chia đều theo nguồn** (`origin`), để tập nào cũng có cả mẫu `cruise-ac` lẫn `synthetic`.

```python
from sklearn.model_selection import GroupShuffleSplit

groups = [key(r["text"]) for r in records]
gss = GroupShuffleSplit(n_splits=1, test_size=0.15, random_state=42)
train_idx, val_idx = next(gss.split(records, groups=groups))
```

---

## Bước 5. Huấn luyện

```bash
cd ml-service && source .venv/bin/activate
pip install -e ".[train]"
accheck-ml-train --bio-file data/processed/bio_token_labels.json \
                 --output-dir data/models/deberta-extractor \
                 --epochs 10 --batch-size 8 --lr 1e-5
```

| Tham số | Giá trị | Vì sao |
|---|---|---|
| Mô hình nền | `microsoft/deberta-v3-base` | gán nhãn token tốt, cỡ base chạy được trên CPU |
| learning rate | 1e-5 | dữ liệu nhỏ; học chậm để không phá kiến thức đã tiền huấn luyện |
| epoch | 10 | đủ để hội tụ với khoảng 142 câu; có chọn checkpoint tốt nhất nên không sợ học quá |
| batch | 8 | vừa RAM khi chạy CPU |
| weight decay | 0,01 | giảm học thuộc lòng |
| hàm mất mát | cross-entropy có trọng số lớp, bỏ qua nhãn `-100` | chống đoán toàn `O` |
| chọn checkpoint | F1 của seqeval trên tập kiểm định, sau mỗi epoch; giữ tối đa 2 bản | lấy bản tốt nhất chứ không phải bản cuối |
| seed | 42 | chạy lại ra cùng kết quả |
| `--cpu` | tùy chọn | ép chạy CPU khi máy không có GPU (chậm hơn nhiều) |

Docstring ở đầu file có nhắc tới warmup và gradient clipping, nhưng `TrainingArguments` hiện **chưa đặt** hai tham số
này. Muốn dùng thì thêm `warmup_ratio=0.1, max_grad_norm=1.0`.

**Mỗi epoch diễn ra:**

1. Chạy hết tập huấn luyện theo từng lô 8 câu, tính mất mát có trọng số, cập nhật trọng số mô hình.
2. Chạy tập kiểm định, tính precision, recall, F1 của seqeval **theo cụm thực thể**. Một cụm chỉ được tính đúng khi
   đúng cả loại lẫn ranh giới đầu cuối.
3. Lưu checkpoint; cuối cùng nạp lại bản có F1 cao nhất.

**Đầu ra trong `data/models/deberta-extractor/`:**

| File | Nội dung |
|---|---|
| `model.safetensors` | trọng số mô hình |
| `config.json` | cấu hình, gồm cả bảng nhãn `id2label` |
| tokenizer (`spm.model`, `tokenizer_config.json`…) | để tách từ giống hệt lúc huấn luyện |
| `label_maps.json` | bảng `label2id` / `id2label` |

---

## Bước 6. Đánh giá

Có hai mức, đo hai thứ khác nhau:

| Mức | Lệnh | Đo gì | Chỉ số |
|---|---|---|---|
| Trích xuất | tự chạy cuối `accheck-ml-train` | DeBERTa tách thực thể đúng không | precision, recall, F1 theo cụm (seqeval) |
| Toàn pipeline | `accheck-ml-eval --dataset …` | cả hệ thống ra đúng loại xung đột không | ma trận nhầm lẫn 6×6, precision/recall/F1 từng loại, macro-F1, accuracy |

**Lưu ý để kết quả đáng tin:**

- `accheck-ml-eval` hiện chạy trên **chính 200 mẫu** đã dùng để sinh nhãn huấn luyện, nên kết quả sẽ lạc quan hơn thực
  tế. Báo cáo chính thức nên dùng tập kiểm tra giữ riêng (mục 4.4).
- Script chỉ chấm **xung đột đầu tiên** hệ thống trả về cho mỗi mẫu.
- Normal chiếm 69%: đoán toàn Normal đã được accuracy 0,69. Phải nhìn **macro-F1** và F1 từng loại.
- So sánh công bằng: chạy `accheck-ml-eval` một lần khi **chưa có** checkpoint (bản regex) và một lần **có** checkpoint,
  trên cùng tập. Chênh lệch đó chính là đóng góp của DeBERTa.

---

## Bước 7. Triển khai và theo dõi

1. Đặt thư mục mô hình vào `ml-service/data/models/deberta-extractor/`.
2. Đặt `ML_MEM_LIMIT=2g` trong `reqsentinel/.env`, khởi động lại ml-service (`docker restart reqsentinel-ml-1`).
3. Kiểm tra `GET /api/v1/health`: `model_version` phải có dạng `deberta@<thời điểm>+all-MiniLM-L6-v2`.
4. Theo dõi trên trang Quản trị: số lần chạy theo phiên bản mô hình, tỉ lệ nhất quán, xung đột bị BA đánh dấu "Báo nhầm".
   Tỉ lệ báo nhầm tăng sau khi đổi mô hình là dấu hiệu phải quay lại bản trước.
5. Định kỳ xuất dataset từ đánh giá của BA, quay lại **Bước 2**.

---

## 8. Danh sách việc cần làm, theo thứ tự ưu tiên

| # | Việc | Mã / dữ liệu sửa | Ảnh hưởng |
|---|---|---|---|
| 1 | Tìm từ khóa phạm vi và phủ định theo **ranh giới từ** | `generate_bio_labels.py` | bỏ 26 nhãn SCOPE sai |
| 2 | Cắt mệnh đề mục đích và mạo từ khỏi tài nguyên | `generate_bio_labels.py` (dùng chung `_PURPOSE_BOUNDARY`) | sửa 35 cụm tài nguyên quá dài |
| 3 | Cho dấu phẩy sau vai trò là tùy chọn | `generate_bio_labels.py` | gỡ một phần trong 44 câu thiếu thực thể |
| 4 | Làm sạch khoảng trắng, ký tự; gộp câu trùng | dataset 200 mẫu | 13 câu thừa khoảng trắng, 2 cặp trùng |
| 5 | Gán nhãn tay phần còn sai, theo quy ước mục 3.7 | `bio_token_labels.json` | nhãn bạc thành nhãn vàng |
| 6 | Bổ sung câu có điều kiện và phủ định (30–50 câu mỗi loại) | dataset + BIO | mô hình học được CONDITION, EFFECT |
| 7 | Chia theo nhóm, giữ riêng tập kiểm tra | `train_deberta_extractor.py` | điểm đánh giá trung thực |
| 8 | Thêm warmup, gradient clipping | `train_deberta_extractor.py` | huấn luyện ổn định hơn |
| 9 | Đánh giá trước và sau khi có DeBERTa trên cùng tập kiểm tra | `accheck-ml-eval` | đo được đóng góp của mô hình |

Làm xong mục 1–4 rồi chạy lại `accheck-ml-labels` là nhãn đã sạch hơn rõ rệt mà chưa cần gán tay.

---

## 9. Lệnh nhanh

```bash
cd ml-service && source .venv/bin/activate
pip install -e ".[dev,train]"

# --- bộ dữ liệu mở rộng (mục 10) ---
python -m accheck_ml.training.fetch_sources            # tải 103 nguồn → data/raw/external/ (~560 MB)
docker build -t accheck-harvest:local - <<'EOF'
FROM python:3.12-slim
RUN apt-get update -qq && apt-get install -y -qq --no-install-recommends poppler-utils catdoc libarchive-tools
RUN pip install -q pandas pyarrow openpyxl odfpy python-docx
EOF
docker run --rm -u $(id -u):$(id -g) -v "$PWD":/app -w /app accheck-harvest:local \
       python -m accheck_ml.training.harvest_external   # sơ chế (chạy trong container vì dữ liệu lạ)
python -m accheck_ml.training.build_expanded_dataset    # BIO + PM + nhãn xung đột + chia tập + gộp với 200 mẫu
accheck-ml-train --bio-file data/processed/bio_token_labels_merged.json --train-licenses train unknown
#   (không có GPU: dùng Kaggle — colab/train_deberta_kaggle.ipynb, chi tiết mục 10.5; qua CLI:
#    kaggle datasets version -p <thư mục có accheck_colab_package.zip>; kaggle kernels push -p <thư mục notebook>;
#    kaggle kernels output <user>/<kernel> -p out/ → giải nén deberta-extractor.zip vào data/models/)
accheck-ml-eval  --dataset data/processed/hybrid_accheck_dataset_merged.json --split test --per-label 100
accheck-ml-eval  --dataset data/processed/hybrid_accheck_dataset_merged.json --split test_core

# sinh nhãn BIO (sau khi sửa dataset / bộ sinh nhãn)
accheck-ml-labels --dataset data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json \
                  --output  data/processed/bio_token_labels.json

# huấn luyện
accheck-ml-train  --bio-file data/processed/bio_token_labels.json \
                  --output-dir data/models/deberta-extractor --epochs 10 --batch-size 8 --lr 1e-5

# dò ngưỡng so khớp/suy luận trên tập val (mục 10.6)
python -m accheck_ml.training.tune_reasoner

# đánh giá toàn pipeline
accheck-ml-eval   --dataset data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json

# bộ dữ liệu mở rộng: model chính train trên Kaggle với --oversample gold-projected=3 (mục 10.5);
# đánh giá theo tập (in thêm theo loại câu, cách gán nhãn, nguồn nhãn BIO, khoảng tin cậy)
python -m accheck_ml.training.evaluate_dataset --dataset data/processed/hybrid_accheck_dataset_merged.json --split test
python -m accheck_ml.training.build_core_ext   # 75 mẫu bổ sung (Claude viết, chưa người kiểm)
python -m accheck_ml.training.evaluate_dataset --dataset data/processed/test_core_ext.json --split test_core_ext

# xem từng bước (trích xuất, điểm cosine, lý do đoán sai) trên mẫu viết sẵn trong debug_case.py
python -m accheck_ml.training.debug_case
```

---

## 10. Bộ dữ liệu mở rộng (07/12/2026): 103 nguồn ngoài + 200 mẫu gốc

Dataset 200 mẫu chỉ có 2 lĩnh vực (e-commerce, CMS) và toàn câu dạng "As a …". Phần này mở rộng sang 35 lĩnh vực
và thêm câu dạng requirement/chính sách ("Doctors can view…", "The system shall allow nurses to…").

### 10.1. Đường đi của dữ liệu

```mermaid
flowchart TD
    S[data/sources.json<br/>103 nguồn: 60 Zenodo, 25 Hugging Face, 18 GitHub] -->|fetch_sources.py| X[data/raw/external/&lt;slug&gt;/<br/>file gốc + _source.json]
    X -->|harvest_external.py<br/>chạy trong Docker| H[data/interim/harvest_sentences.jsonl<br/>90.483 câu đã làm sạch, bỏ trùng]
    X -->|harvest_external.py| A[data/interim/harvest_annotations.jsonl<br/>27.820 câu có sẵn nhãn của tác giả]
    E[data/interim/external_stories.json<br/>Dalpiaz + Library/Restaurant] --> B
    H --> B[build_expanded_dataset.py]
    A --> B
    O[dataset 200 mẫu + BIO gốc] --> B
    G[data/interim/bio_synthetic_gold.json<br/>2.000 câu sinh có nhãn chuẩn] --> B
    B --> M1[data/processed/hybrid_accheck_dataset_merged.json<br/>15.178 mẫu kiểm tra xung đột]
    B --> M2[data/processed/bio_token_labels_merged.json<br/>13.267 câu gắn nhãn BIO]
    B --> R[data/interim/bio_needs_review.json<br/>câu cần người rà]
```

`data/raw/external/` và `data/interim/harvest_*.jsonl` không đưa lên git (lớn, tạo lại được bằng lệnh ở mục 9).

### 10.2. Sơ chế (`harvest_external.py`)

1. **Bóc chữ** từ csv, xlsx, ods, parquet, json(l), docx, doc, pdf, html/xml, rtf, txt, kể cả file nằm trong zip/rar
   lồng nhau. Khối chữ lặp hệt nhau (vd. prompt lặp trong log chat) chỉ xử lý 1 lần.
2. **Tách câu**: nối dòng bị ngắt giữa câu, tách theo dấu câu, bỏ số thứ tự và mã yêu cầu ở đầu câu ("FR-12:", "1."),
   bỏ nhãn "Sentence:", "NLACP:".
3. **Nhận dạng loại câu**: `story` ("As a …, I want/cannot …") hoặc `requirement` ("<chủ ngữ> shall/must/can/may/
   is allowed to …"). Bỏ câu có chủ ngữ là "we", "this paper", "the model"… (câu văn bài báo).
4. **Làm sạch**: chuẩn hóa Unicode, khoảng trắng, dấu nháy, ghép lại dấu câu bị tách token; bỏ câu < 5 hoặc > 70 từ,
   câu không phải tiếng Anh, câu còn chỗ trống mẫu ("As a &lt;role&gt;").
5. **Loại trùng** trong nguồn, giữa các nguồn (giữ bản ở nguồn có giấy phép rõ nhất) và với dữ liệu đã có.
6. **Gắn nhãn phụ**: lĩnh vực (từ khóa trong câu → đa số trong file → khai báo trong `sources.json`), giấy phép
   (`train` / `restricted` / `unknown`), dữ liệu do máy sinh (`generated`).
7. **Đánh dấu câu nói về phân quyền**: chủ ngữ phải là vai trò người dùng (không phải "the system", "the image"),
   động từ là thao tác trên dữ liệu, tách được tài nguyên. Câu "The system shall allow X to …" lấy X làm vai trò.

Kết quả: 90.483 câu (11.917 story, 78.566 requirement), trong đó 22.875 câu nói về phân quyền.

### 10.3. Dựng bộ dữ liệu (`build_expanded_dataset.py`)

**A. Chọn câu.** Từ 22.875 câu phân quyền + 1.236 câu Dalpiaz: bỏ tiền tố "TRUE/FALSE" (cột nhãn của genpy-nlacps dính
vào câu), bỏ câu có ký tự lạ/câu hỏi, vai trò không phải người dùng ("Everyone who", "attacker", "anyone", "While the
user"), tài nguyên rỗng / dài hơn 6 từ / bắt đầu bằng từ chức năng / dính động từ ("competency should be able"). Nguồn
`orgaccess` (LLM sinh, rập khuôn) chỉ lấy 1.000 câu. Còn **10.670 câu**.

**B. Nhãn BIO** (13 nhãn như mục 3.1):

| Chất lượng | Số câu | Cách gán |
|---|---|---|
| `synthetic-gold` | 2.000 | câu sinh từ mẫu (`generate_synthetic_stories.py`, 8 lĩnh vực) nên biết chắc vị trí từng thực thể; ưu tiên câu có phạm vi, điều kiện (cả điều kiện thời gian, điều kiện đứng đầu câu), phủ định; luôn nằm trong `train` |
| `gold-projected` | 910 | nhãn subject/action/resource/condition, allow/deny **của tác giả gốc** (Sakuna, NLACP) chiếu lên câu; chỉ nhận câu chiếu được đủ vai trò, hành động, tài nguyên và có động từ phân quyền |
| `silver` | 10.057 | luật: câu story dùng `generate_bio_labels`; câu requirement chiếu vai trò/hành động/tài nguyên đã tách lên câu; phạm vi, điều kiện, phủ định tìm trong mệnh đề chính |
| `silver-reviewed` | 300 | BIO của dataset 200 mẫu (giữ nguyên) |
| cần rà | 27 | thiếu thực thể → `data/interim/bio_needs_review.json`, không đưa vào bộ train |

Quy ước CONDITION (áp dụng chung cho nhãn luật và nhãn tác giả): span **gồm cả từ dẫn** — "during business hours",
"only when the patient confirms the change", "provided the customer has given consent". Từ dẫn nhận được: only
if/when/during/after/before/while/until, unless, provided (that), as long as, on condition that, in case, except
when/if/for, if, when(ever), while, during, before, after, until, once + mệnh đề, outside (of) business/working hours,
within + mốc thời gian. Điều kiện cắt ở dấu câu, "so that", "in order to", "for the purpose", "but", "then" hoặc thực thể
kế tiếp; bỏ "if" nghĩa "liệu" (I want to know if…), "only once", "while" nghĩa đối lập (while students can…), từ dẫn
viết hoa giữa câu (tên nút "Join Before Host"). Nếu RESOURCE nuốt điều kiện ("test results once they have returned")
thì cắt RESOURCE. Nhãn điều kiện của tác giả thiếu từ dẫn ("customer has provided consent") được nới sang trái. Rà
ngẫu nhiên 25 cụm nhãn luật: ~85% đúng ranh giới.

**C. Mẫu kiểm tra xung đột** (cùng định dạng dataset 200 mẫu, thêm các trường `split`, `domain`, `kind`,
`label_method`, `license_use`, `generated`):

- `source-verdict` (4.011 mẫu): bộ Sakuna có sẵn cặp (câu, policy, kết luận của tác giả). Đổi kết luận sang nhãn đề tài:
  `correct` → Normal; `allow_deny` → Effect; `incorrect_action` → Action; `incorrect/missing_condition` → Condition;
  `missing_rule`, `incorrect/missing_subject`, `incorrect/missing_resource` → Missing Permission; bỏ các lỗi về
  `purpose` (đề tài không có khái niệm này). Mỗi câu lấy tối đa 1 mẫu cho mỗi nhãn; bỏ câu không phải chính sách.
- `perturbation` (10.967 mẫu): dựng dòng PM **từ chính nhãn BIO** của câu (khớp hoàn toàn = Normal), rồi làm lệch 1
  thuộc tính: đảo Allow/Deny (Effect), đổi sang hành động khác nhóm nghĩa (Action), thêm/đổi điều kiện không tầm thường
  (Condition), đổi sang vai trò khác cùng lĩnh vực (Missing Permission), đổi own↔all (Scope, chỉ với câu có từ phạm vi).
  Vai trò thay thế cho Missing phải **khác hẳn** vai trò gốc: khác từ chính, khác nhóm gần nghĩa (user/customer/client,
  admin/administrator, doctor/physician/HCP, teacher/instructor…), không xuất hiện trong câu. Mỗi mẫu thêm 0–3 **dòng
  gây nhiễu** (dòng PM đúng của câu khác cùng lĩnh vực, vai trò không chung từ / khác nhóm nghĩa, tài nguyên khác), dòng
  đúng đặt ở vị trí ngẫu nhiên → PM nhiều dòng như thực tế. Nhãn, dòng nhiễu chọn theo băm của câu nên chạy lại cho kết
  quả y hệt.

**D. Chia tập** 80/10/10 **theo khuôn câu**: thay các thực thể bằng tên nhãn ("An HCP can view a lab procedure" →
"ROLE can ACTION RESOURCE"), băm khuôn để chọn phần. Câu cùng khuôn và mọi biến thể xung đột của chúng nằm cùng 1 phần
→ tập test không chứa bản sao gần giống tập train (trước khi sửa: 200/1.138 câu BIO test có khuôn trùng train). Dataset
200 mẫu gốc giữ nguyên thành phần `test_core` để so với kết quả cũ.

### 10.4. Kết quả

| | train | val | test | test_core (200 gốc) | Tổng |
|---|---|---|---|---|---|
| Mẫu kiểm tra xung đột | 11.896 | 1.740 | 1.342 | 200 | **15.178** |
| Câu BIO | 10.694 | 1.300 | 973 | 300 | **13.267** |

| Nhãn (mẫu mới) | Normal | Missing | Condition | Effect | Action | Scope |
|---|---|---|---|---|---|---|
| Số mẫu | 5.180 | 2.669 | 2.539 | 2.207 | 2.153 | 230 |

- Số dòng PM mỗi mẫu: 1 dòng 3.420, 2 dòng 3.691, 3 dòng 5.232, 4 dòng 2.385, 5–12 dòng 250 (mẫu Sakuna).
- Lĩnh vực: 35 (nhiều nhất: y tế 1.899, giáo dục 1.756, tài chính 1.327, e-commerce 907, nhân sự 885, dữ liệu
  nghiên cứu 730, thư viện 488…); 3.673 mẫu chưa xác định lĩnh vực (`general`).
- Giấy phép: `train` 6.619, `unknown` 8.296 (chủ yếu Sakuna — Hugging Face không ghi giấy phép), `restricted` 63.
  Nếu cần công bố mô hình, train với `--train-licenses train`.
- Nhãn token mới: CONDITION 1.775 cụm, EFFECT 1.112, SCOPE 863 (dataset cũ gần như không có) → mục 3.6 đã có dữ liệu.

**Rà chất lượng** (`python -m accheck_ml.training.audit_dataset` — số trước → sau khi sửa ở bản dữ liệu v2):

| Vấn đề | v1 | v2 |
|---|---|---|
| Vai trò rác ("TRUE the hcp", "attacker", "anonymoususer", "Anyone") | 79 loại | 0 |
| Mẫu Missing có vai trò thay thế đồng nghĩa vai trò gốc | 80 | 0 |
| RESOURCE chứa mệnh đề điều kiện | 85 | 28 (phần lớn là chữ "provided/once" không phải điều kiện) |
| Câu có từ điều kiện mà không có nhãn CONDITION | 1.301 | 622 (phần lớn "within their schedule", "upon joining"…) |
| Câu test cùng khuôn với câu train | 200 / 1.138 | 0 |

### 10.5. Huấn luyện DeBERTa (08/12/2026)

Máy cục bộ không có GPU (CPU ~20 s/bước do Docker thiếu RAM) → train trên **Kaggle, GPU Tesla T4**, transformers
5.20.2, torch 2.11. Code train vẫn là `train_deberta_extractor.py` trong repo; Kaggle chỉ chạy nó. Notebook
`colab/train_deberta_kaggle.ipynb` (bản Colab: `colab/train_deberta_colab.ipynb`), dữ liệu đóng gói
`colab/accheck_colab_package.zip` (script train + `bio_token_labels_merged.json`). Cấu hình: `microsoft/deberta-v3-base`,
lr 3e-5, batch 16, warmup 10%, trọng số lớp, FP16. Thời gian: ~1 / 2 / 4 phút cho 25 / 50 / 100% dữ liệu (3 epoch);
model chính 4 epoch ~6 phút.

Sửa khi chạy trên transformers 5.x: model nạp theo kiểu số của checkpoint (FP16) → lỗi
`Attempting to unscale FP16 gradients` → ép `model.float()` sau khi nạp.

**Đường học** (F1 thực thể, seqeval micro; 3 epoch; dữ liệu v2):

| Câu train | F1 val | test (tất cả) | test — nhãn tác giả | test — requirement | test — story | test_core |
|---|---|---|---|---|---|---|
| 2.673 (25%) | 0,896 | 0,878 | 0,717 | 0,840 | 0,938 | 0,939 |
| 5.347 (50%) | 0,927 | 0,914 | 0,757 | 0,877 | 0,974 | 0,945 |
| 10.694 (100%) | 0,943 | 0,937 | 0,783 | 0,905 | 0,988 | 0,955 |

Điểm vẫn tăng khi gấp đôi dữ liệu (+3,6 điểm 25→50%, +2,3 điểm 50→100%) → thêm dữ liệu còn có ích, nhất là câu
requirement và nhãn tác giả; câu story đã bão hòa.

**Model v2** (4 epoch, không tăng trọng số; val F1 0,949; số liệu đường học lưu ở
`learning_curve/`):

| Tập | micro-F1 | ROLE | ACTION | RESOURCE | SCOPE | CONDITION | EFFECT |
|---|---|---|---|---|---|---|---|
| test (tất cả) | 0,947 | 0,991 | 0,991 | 0,903 | 0,857 | 0,570 | 0,969 |
| test — nhãn tác giả (gold-projected) | 0,813 | 0,963 | 0,957 | 0,709 | – | 0,455 | 0,857 |
| test — nhãn luật (silver) | 0,968 | 0,994 | 0,997 | 0,924 | 0,896 | 0,742 | 1,000 |
| test — requirement | 0,921 | 0,985 | 0,986 | 0,857 | 0,826 | 0,528 | 0,969 |
| test — story | 0,989 | 1,000 | 1,000 | 0,969 | 0,917 | 0,923 | – |
| test_core (200 gốc) | 0,949 | 0,995 | 0,967 | 0,900 | 0,907 | (không có nhãn) | – |

So với bản dữ liệu v1 (còn rò rỉ khuôn câu): micro-F1 giữ nguyên (0,948 → 0,947) dù tập test đã sạch rò rỉ;
CONDITION 0,450 → 0,570. Nhãn luật cho điểm cao hơn nhãn tác giả (0,968 vs 0,813): một phần là model học lại chính
luật đã sinh nhãn → số trên nhãn tác giả phản ánh đúng hơn. BIO gốc của test_core không có nhãn CONDITION (làm khi luật
cũ chưa nhận ra điều kiện), nên điều kiện model tìm thấy ở đó bị tính là sai.

**Thử thêm dữ liệu tổng hợp** (v3: 4.000 câu sinh, 80% dạng requirement, trọng số điều kiện ×1,5 — `generate_synthetic_stories
--per-domain 500 --story-share 0.2 --condition-boost 1.5`): micro-F1 test 0,947 → 0,949, nhãn tác giả 0,813 → 0,806,
CONDITION 0,570 → 0,540, test_core 0,949 → 0,948 → không hơn (câu theo mẫu không giúp với câu thật của tác giả) → **giữ
model v2** và 2.000 câu tổng hợp. Model v3 không dùng.

**Tăng trọng số câu nhãn tác giả** (v4, model đang dùng): cùng dữ liệu v2, thêm `--oversample gold-projected=3` (731 câu
gold-projected trong train được lặp 3 lần — ít nhưng là câu thật, ranh giới do tác giả nguồn đặt). Khác với thêm câu tổng
hợp, cách này giúp đúng chỗ yếu:

| micro-F1 | v2 | **v4** |
|---|---|---|
| test (tất cả) | 0,947 | **0,953** |
| test — CONDITION | 0,570 | **0,615** |
| test — nhãn tác giả | 0,813 | **0,861** |
| test — nhãn tác giả, CONDITION | 0,455 | **0,535** |
| test_core | 0,949 | **0,954** |

Model v2 cất ở `.cache/deberta-extractor-v2/` (không đẩy lên git).

Sửa phía dịch vụ (`services/extractor/deberta_extractor.py`): ghép span theo vị trí ký tự trong câu gốc (trước đây nối
các mảnh subword bằng dấu cách → "Hr  Officer", "Profile ."), bỏ từ phạm vi khỏi tài nguyên theo nguyên từ (trước đây
`replace("own")` làm hỏng "Download"), "my/our X" trong mệnh đề chính → phạm vi own. Suy luận CPU ~0,2 s/câu.

**Trích nhiều quyền mỗi câu** (`services/extractor/entity_grouping.py`): câu requirement hay gộp nhiều quyền ("can view,
edit and delete records but cannot export them"); trước đây extractor lấy span đầu mỗi loại → chỉ kiểm được "view". Nay
mỗi ACTION thành 1 thực thể, ghép với RESOURCE gần nhất phía sau (không có thì phía trước), phủ định nếu có EFFECT đứng
trước trong cùng vế câu (không cách bởi but/while/;), SCOPE nằm giữa hành động và tài nguyên, vai trò là ROLE gần nhất
đứng trước ("Managers can approve…, while employees can submit…"); tối đa 4 quyền/câu; điều kiện dùng chung. Phía dịch
vụ thêm: cắt span RESOURCE/ROLE tại chỗ ngắt vế (model đôi khi gộp "records but cannot export them"), và khi model không
gắn EFFECT thì xét từ phủ định (cannot, must not…) theo từng quyền thay vì cả câu. User story ("As a…") theo quy ước chỉ nêu 1 nhu cầu → giữ 1 quyền. `build_expanded_dataset` dựng
các dòng PM "đúng" bằng **cùng** module này (mẫu perturbation biến đổi dòng chính; Missing đổi vai trò ở mọi dòng của câu).
Nhãn BIO không đổi → không cần train lại.

### 10.6. Sửa khâu so khớp và suy luận, dò ngưỡng trên tập val

Phân tích lỗi (DeBERTa + ngưỡng cũ) cho thấy 3 lỗi không thuộc dữ liệu:

1. **Missing Permission → Normal** (70/100 mẫu): điểm so khớp là tổng có trọng số, nên action + resource trùng là đủ
   vượt ngưỡng dù vai trò khác hẳn ("camp administrator" vs "Public Health Agent"). → thêm `ROLE_MIN_SIM`,
   `RESOURCE_MIN_SIM`: dòng PM có độ giống vai trò / tài nguyên dưới ngưỡng thì không được ghép.
2. **Normal → Condition** (18%): điều kiện so sánh bằng chuỗi tuyệt đối, lệch ranh giới 1 từ là thành xung đột.
   → so bằng tỉ lệ từ nội dung trùng nhau (`CONDITION_MATCH_SIM`, bỏ từ dẫn, đưa về gốc từ).
3. **missing_condition không bao giờ phát hiện được**: luật chỉ xét "PM có điều kiện mà câu không có". → thêm chiều
   ngược lại: câu có điều kiện (không tầm thường) mà PM cấp quyền vô điều kiện (`CONDITION_MISSING_IN_PM`).

Thêm 1 điều chỉnh từ phân tích lỗi trên test_core: thực thể trích từ **Acceptance Criteria** không khớp dòng PM nào
không bị báo Missing (`MISSING_FROM_AC=false`) — AC thường mô tả hành vi giao diện ("user sees an error message"), không
phải yêu cầu cấp quyền; thực thể AC khớp được vẫn được kiểm tra effect/scope/condition/action như cũ.

Thêm 2 luật từ phân tích lỗi trên test_core (rút ra từ chính tập này → ghi rõ khi báo cáo):

- **Scope theo đặc quyền tối thiểu** (`SCOPE_ALL_REQUIRES_MENTION=true`): yêu cầu không nêu phạm vi mà PM cấp `all` →
  Scope Conflict. Trong 200 mẫu gốc, dạng "PM all + câu không có từ phạm vi" có 6/6 mẫu là Scope Conflict, 0 Normal.
  Kèm "my/our X" = own (26 mẫu "my + PM own" đều Normal). Không ảnh hưởng bộ mới (PM chỉ có scope khi câu có từ phạm vi).
- **Từ định cấp vai trò**: dòng PM có thêm senior/junior/lead/chief/head/assistant/trainee/read-only/premium… mà yêu cầu
  không có ("Senior Order Manager" vs "Order Manager", "B2B Read-Only User" vs "B2B User") → không ghép, dù SBERT cho
  độ giống ~0,9. 7/10 lỗi Missing trên test_core thuộc dạng này.

**Dò ngưỡng** (`python -m accheck_ml.training.tune_reasoner`): trích xuất chạy 1 lần, thử 392 tổ hợp
(ALIGNMENT_THRESHOLD × ROLE_MIN_SIM × RESOURCE_MIN_SIM × CONDITION_MATCH_SIM × CONDITION_MISSING_IN_PM) trên **tập val**
(≤150 mẫu/nhãn, PM nhiều dòng), chọn theo Macro-F1, rồi mới chấm test/test_core. Kết quả ghi ở
`data/processed/reasoner_tuning.json`. Vùng tốt phẳng: ROLE_MIN_SIM 0,6–0,8 và RESOURCE_MIN_SIM 0,3–0,4 cho Macro-F1 val
0,872–0,875; dò lại sau khi trích nhiều quyền: 0,911, cấu hình hiện tại vẫn nằm trong nhóm cao nhất (dò 3 lần, cùng
cấu hình) → `ALIGNMENT_THRESHOLD=0.45`,
`ROLE_MIN_SIM=0.6`, `RESOURCE_MIN_SIM=0.4`, `CONDITION_MATCH_SIM=0.5`, `CONDITION_MISSING_IN_PM=true`,
`MISSING_FROM_AC=false`, `SCOPE_ALL_REQUIRES_MENTION=true` (mặc định trong `core/config.py`, `.env.example`).

**So điều kiện ngược chiều**: tỉ lệ từ trùng coi "outside business hours" và "during business hours" là giống nhau. Nay
`condition_similarity` trả 0 khi hai điều kiện thuộc 2 nhóm từ ngược chiều (before/until ↔ after/once,
during/within/while ↔ outside, with ↔ without, if/when ↔ unless/except) hoặc nêu số khác nhau ("30 days" ↔ "14 days").
Luật này viết **sau khi** xem lỗi trên bộ test_core_ext (mục dưới); trên test và test_core điểm không đổi.

**Kết quả toàn pipeline** (`evaluate_dataset`; DeBERTa v4 + trích nhiều quyền + reasoner mới; test: **toàn bộ** 1.342
mẫu; trong ngoặc là khoảng tin cậy 95% bootstrap 1.000 lần):

| Tập | Extractor | Reasoner | Accuracy | Macro-F1 |
|---|---|---|---|---|
| test_core (200 gốc) | luật | cũ (trước mở rộng) | 77,5% | 0,644 |
| test_core (200 gốc) | luật | mới | 85,5% [80,5–90,0] | 0,771 [0,675–0,838] |
| test_core (200 gốc) | DeBERTa | cũ | 83,0% | 0,705 |
| test_core (200 gốc) | **DeBERTa** | **mới** | **94,5% [91,0–97,5]** | **0,903 [0,833–0,954]** |
| test (1.342) | luật | mới | 51,0% [48,3–53,5] | 0,492 [0,435–0,536] |
| test (1.342) | **DeBERTa** | **mới** | **89,3% [87,7–91,0]** | **0,890 [0,866–0,908]** |
| ↳ câu requirement (937) | luật → DeBERTa | mới | 45,8% → 85,2% | 0,445 → 0,849 |
| ↳ câu story (405) | luật → DeBERTa | mới | 63,0% → 98,8% | 0,600 → 0,989 |
| ↳ perturbation, BIO luật (890) | luật → DeBERTa | mới | 59,2% → 97,4% | 0,567 → 0,967 |
| ↳ **perturbation, BIO nhãn tác giả (83)** | luật → DeBERTa | mới | **50,6% → 86,7%** [79,5–94,0] | **0,401 → 0,846** |
| ↳ **mẫu Sakuna — kết luận của tác giả khác (369)** | luật → DeBERTa | mới | **31,2% → 70,2%** [65,3–74,8] | **0,277 → 0,696** |
| test_core_ext (75, Claude viết, **chưa người kiểm**) | DeBERTa | mới | 96,0% [90,7–100] | 0,958 |

Từng bước cải thiện trên test (DeBERTa + reasoner mới): trích 1 quyền/câu, model v2: 82,8% (requirement 76,2%, Sakuna
51,2%) → trích nhiều quyền: 87,1% (requirement 82,4%, Sakuna 68,0%) → model v4: 87,9% (83,5%, 70,5%) → vai trò riêng
cho từng quyền + cắt tài nguyên tại chỗ ngắt vế: 89,3% (85,2%, 70,2%). test_core giữ 94,5%.

F1 từng lớp (DeBERTa v4 + reasoner mới):

| Tập | Normal | Missing | Action | Effect | Scope | Condition |
|---|---|---|---|---|---|---|
| test_core | 0,97 | 0,78 (cũ 0,08) | 0,93 | 1,00 | 0,96 (cũ 0,56) | 0,78 |
| test | 0,92 | 0,78 (cũ 0,06) | 0,83 | 0,95 | 0,93 | 0,93 |
| test — Sakuna | 0,74 | 0,45 | 0,59 | 0,86 | – | 0,84 |
| test_core_ext | 0,88 | 0,97 | – | – | 0,97 | 0,97 |

**test_core_ext** (`python -m accheck_ml.training.build_core_ext` → `data/processed/test_core_ext.json`): 75 mẫu theo phong
cách bộ gốc (user story e-commerce/CMS + AC + PM, có PM nhiều dòng) — 20 Missing, 20 Scope, 20 Condition, 15 Normal "khó"
(điều kiện/phạm vi diễn đạt khác nhưng cùng nghĩa). **Do Claude viết, nhãn chưa được người kiểm** (`label_method =
claude-authored`, `needs_human_review = true`), không dùng để train/dò ngưỡng, báo cáo riêng. Lần chấm đầu (trước luật điều
kiện ngược chiều): 90,7% — 5/7 lỗi là điều kiện ngược chiều/khác số; sau khi thêm luật: 96,0% → con số 96% là **sau khi
đã xem lỗi**, chỉ mang tính tham khảo.

**Đọc số cho đúng:**
- Mẫu `perturbation` có BIO luật (890 mẫu) dựng PM từ chính nhãn luật, và DeBERTa học từ nhãn luật đó → 95,3% là **cận
  trên**. Mẫu perturbation có BIO **nhãn tác giả** (83 mẫu) ít vòng tròn hơn: dòng PM đúng lấy từ nhãn của tác giả nguồn,
  không phải từ luật của đề tài → 86,7%.
- **Mẫu Sakuna là phép đo độc lập nhất** (câu, policy và kết luận đều do tác giả khác làm): 70,2%. Phần còn sai chủ yếu là
  `incorrect_resource/subject` (Missing 0,48) — thay đổi rất nhỏ (số ít/số nhiều, thêm định ngữ) mà SBERT coi là giống.
- test_core (viết tay, có AC) là con số chính để so với kết quả cũ của đề tài (77,5% → 94,5%), nhưng 2 luật ở trên rút ra
  từ phân tích lỗi trên chính tập này, và mỗi lớp xung đột chỉ có 10–16 mẫu (khoảng tin cậy Macro-F1 0,83–0,95).

### 10.7. Hạn chế còn lại

- **Trích nhiều quyền**: đã làm (mục 10.5). Còn giới hạn: hành động không có tài nguyên riêng mượn tài nguyên gần nhất;
  nhiều vai trò cho cùng 1 hành động ("LHCP or patient may view…") chỉ lấy vai trò gần nhất; hành động bị model gộp vào
  tài nguyên thì mất (cắt tài nguyên không khôi phục được hành động).
- Nhãn `silver` và lĩnh vực là gán tự động. 400 câu test trong `data/interim/gold_review.csv` đã được **Claude rà**
  (mục 10.8) nhưng **chưa có người kiểm**; người rà vẫn dùng file gốc → `gold_review import` → tập `test_gold`.
- CONDITION trên nhãn tác giả 0,535 (v2: 0,455): ranh giới cụm điều kiện của tác giả không thống nhất (lúc có từ dẫn, lúc
  không; lúc cả mệnh đề, lúc 2 từ). Thêm câu tổng hợp không giúp; tăng trọng số câu nhãn tác giả giúp một phần (mục 10.5).
- test_core: mỗi lớp xung đột 10–16 mẫu. test_core_ext thêm 20 mẫu/lớp nhưng do Claude viết → cần người duyệt nhãn trước
  khi dùng làm số chính thức.
- Scope Conflict ít (230 mẫu mới, 19 trong test) vì chỉ tạo được khi câu có từ phạm vi (own/all/assigned).
- BIO gốc của test_core chưa có nhãn CONDITION/EFFECT cho các câu có điều kiện; không tự sửa vì là dữ liệu chính của đề tài.
- Chỉ train 1 lần (1 seed); chưa đo dao động giữa các lần train.

### 10.8. Rà lại 400 câu test (Claude rà, chưa người kiểm)

400 câu test (`gold_review.csv`, phân tầng theo loại câu/lĩnh vực, ưu tiên câu có phạm vi/điều kiện/phủ định) được Claude
đọc từng câu theo quy ước trong `gold_review.py`; bản rà ở `data/interim/gold_review_claude.csv` (cột `note` ghi
"claude: …" và lý do mỗi chỗ sửa), file gốc giữ nguyên cho người rà. Kết quả: giữ 236, sửa 161, bỏ 3 câu hỏng → 397 câu,
nhập bằng `gold_review import --quality gold-claude --split test_gold_claude` → `data/processed/bio_gold_claude_test.json`.
Loại sửa nhiều nhất: điều kiện thiếu từ dẫn ("provided that…", "only if…"), câu liệt kê nhiều hành động/tài nguyên mà
nhãn chỉ lấy cái đầu, tài nguyên dính đuôi ("NORAM region but not", "variants directly"), vế "hệ thống gửi thông báo
sau khi…" bị coi là điều kiện, điều kiện bị bỏ sót ("in an emergency", "without permission").

Chấm DeBERTa v4 (`python -m accheck_ml.training.evaluate_bio_gold`, F1 thực thể khớp đúng ranh giới):

| 397 câu | micro | ROLE | ACTION | RESOURCE | SCOPE | CONDITION | EFFECT |
|---|---|---|---|---|---|---|---|
| so với nhãn tự động cũ | 0,943 | 0,989 | 0,990 | 0,909 | 0,945 | 0,635 | 0,982 |
| **so với nhãn đã rà** | **0,850** | 0,972 | 0,948 | 0,718 | 0,915 | 0,402 | 0,903 |
| nhãn đã rà, khớp lỏng (chồng lấn ≥ 1 từ) | – | 0,999 | 0,948 | 0,933 | 0,915 | 0,885 | 0,903 |
| ↳ câu requirement / story (đã rà, khớp đúng) | 0,812 / 0,926 | | | | | | |

Nhãn tự động cũ chỉ khớp 0,866 (micro) với nhãn đã rà → điểm trích xuất trên nhãn tự động (mục 10.5) **cao hơn thực
tế** khoảng 9 điểm. Phần lớn chênh là **ranh giới cụm** (khớp lỏng: RESOURCE 0,93, CONDITION 0,89 — model tìm đúng chỗ
nhưng cắt cụm theo kiểu nhãn tự động); ACTION 0,948 ở cả 2 cách chấm = hành động bị bỏ sót trong câu liệt kê nhiều
hành động. Hướng sửa: rà lại ranh giới trong dữ liệu train theo cùng quy ước rồi train lại.

Giới hạn: người rà là Claude — cùng loại "người gán thứ hai" chứ không phải chuyên gia độc lập; quy ước ranh giới do
chính quy ước của đề tài đặt. Báo cáo phải ghi "Claude rà" và cần người kiểm lại trước khi gọi là gold.

### 10.9. Chuẩn hóa ranh giới nhãn train, DeBERTa v5 (09/12/2026)

`accheck_ml/training/normalize_spans.py` sửa nhãn BIO tự động theo cùng quy ước rà ở mục 10.8, chạy trong
`build_expanded_dataset.bio_record` (chạy lại nhiều lần cho kết quả như nhau):

1. **Câu liệt kê hành động**: sau một ACTION, chuỗi ", V" / " and V" / ", and V" (V là động từ quyền) thành ACTION riêng;
   RESOURCE chồng lên bị cắt sau động từ cuối; nếu mất tài nguyên thì lấy cụm danh từ ngay sau (≤ 5 từ, bỏ mạo từ).
2. **CONDITION** mở rộng sang trái lấy từ dẫn (provided that, only if, unless, before/after, during, within,
   without, …) và "only" đứng trước, không lấn sang cụm khác.
3. **RESOURCE** cắt tại but/while/which/that/because/"(", bỏ mạo từ đầu, bỏ từ chức năng và quá khứ phân từ ở đuôi.
4. **ROLE** bỏ trạng từ ở đuôi.

Khuôn câu dùng để chia train/val/test vẫn tính từ nhãn **trước** chuẩn hóa → cách chia không đổi (lần đầu tính theo
nhãn sau chuẩn hóa thì ~390 câu đổi tập, 54 câu đã rà lọt vào train/val; đã sửa). Độ khớp nhãn tự động với 397 câu đã
rà: micro 0,866 → 0,902 (RESOURCE 0,739 → 0,806; CONDITION 0,511 → 0,702).

Train lại trên Kaggle (T4, 4 epoch, `--oversample gold-projected=3`, 13.252 bản ghi) → **v5**, val F1 0,960.

| | v4 | **v5** |
|---|---|---|
| Trích xuất, 397 câu đã rà (micro) | 0,850 | **0,883** |
| ↳ RESOURCE / CONDITION | 0,718 / 0,402 | **0,758 / 0,653** |
| ↳ câu requirement / story | 0,812 / 0,926 | **0,850 / 0,948** |
| Pipeline test (n=1.341) | 89,3% (F1 0,890) | **89,6% (F1 0,893)** |
| ↳ requirement / gold-projected (macro-F1) | 85,3% / 0,846 | **85,6% / 0,863** |
| test_core (n=200) | 94,5% (F1 0,903) | 94,0% (F1 0,881) |
| Sakuna source-verdict (n=369) | 70,2% | 69,6% |
| test_core_ext (n=75) | 96,0% | 96,0% |

test_core tụt 1 câu, Sakuna tụt 2 câu (v5 sửa đúng 8, làm sai 10, dồn vào vài nhóm biến thể của cùng câu gốc) — nằm
trong khoảng tin cậy; trích xuất tăng rõ nên dùng v5. v4 cất ở `.cache/deberta-extractor-v4`. Vẫn chỉ 1 seed.

### 10.10. Độ dao động giữa các lần train, sửa lỗi "sai chủ thể", hậu xử lý CONDITION (09/12/2026)

**Sai chủ thể (Sakuna `incorrect_subject`).** PM gán hành động cho vai trò khác ("remove" cho IT Staff thay vì HR
Manager). Aligner bỏ dòng đó vì vai trò lệch, rồi ghép sang dòng cùng vai trò nhưng khác hành động ("change") →
reasoner báo nhầm Action Conflict (38 lỗi Missing → Action trên test). Sửa trong `weighted_aligner.py`: nếu có dòng PM
**đúng hành động + tài nguyên nhưng vai trò khác** (SBERT hành động ≥ 0,85) còn dòng cùng vai trò là hành động khác →
không ghép → Missing Permission. Không dò ngưỡng trên test; kiểm trên val trước:

| Pipeline (v5) | val | val Sakuna | test | test Sakuna | test_core |
|---|---|---|---|---|---|
| trước | 92,2% (F1 0,919) | 76,6% | 89,6% (F1 0,893) | 69,6% | 94,0% |
| **sau** | **92,9% (F1 0,927)** | **79,5%** | **90,7% (F1 0,906)** | **74,0%** | 94,0% |

**3 lần train (seed 42 / 13 / 7, cùng dữ liệu và cấu hình, đã có sửa aligner):**

| | seed 42 | seed 13 | seed 7 | trung bình ± độ lệch |
|---|---|---|---|---|
| Trích xuất 397 câu đã rà (micro) | 0,883 | 0,881 | 0,879 | 0,881 ± 0,002 |
| ↳ CONDITION | 0,653 | 0,637 | 0,643 | 0,644 ± 0,008 |
| Pipeline test (n=1.341) | 90,7% | 90,8% | 90,8% | 90,8 ± 0,1% |
| Sakuna source-verdict (n=369) | 74,0% | 74,5% | 74,8% | 74,4 ± 0,4% |
| test_core (n=200) | 94,0% | 93,5% | 93,5% | 93,7 ± 0,3% |

Dao động giữa các lần train nhỏ hơn nhiều so với khoảng tin cậy bootstrap → các chênh 1–2 câu ở mục 10.9 là nhiễu.
Model đang dùng là seed 42.

**Hậu xử lý CONDITION** (`services/extractor/condition_fix.py`, chạy sau `trim_at_clause_break`): (1) cắt đuôi mục đích
("during business hours ~~for auditing purposes~~"); cụm thời gian/nơi chốn cắt tại for/to/if/dấu phẩy; (2) cụm chỉ có
từ dẫn ("only if", "During") kéo tới hết vế; (3) kéo sang trái lấy từ dẫn ("**provided they have** received consent").
Trích xuất CONDITION trên 397 câu: 0,653 → **0,724** (`evaluate_bio_gold --post`); micro 0,883 → 0,887. Pipeline
không đổi (so khớp điều kiện vốn đã chịu lệch ranh giới) — lợi ích là điều kiện hiển thị trong giải thích xung đột đúng
hơn. Lưu ý: luật rút ra từ lỗi trên chính 397 câu này → con số 0,724 có phần lạc quan.

Đã thử và bỏ: tự thêm cụm "without …" khi model không ra điều kiện; bỏ điều kiện ở vế hệ thống ("…, but the session will
expire after 25 minutes"). Cả 2 làm tụt pipeline (test 90,7% → 89,1%) vì bắt nhầm "without changing page" và vì PM của
mẫu silver dựng từ nhãn cũ vẫn chứa các điều kiện đó.

**Lỗi còn lại trên Sakuna test (96 câu sai):** Missing → Action 22 (PM đổi hành động của vai trò khác, SBERT hành động
< 0,85), Missing → Normal 12, Action → Normal 8, Condition ↔ Normal 14.

### 10.11. Không cho hành động "mượn" dòng PM của hành động khác (17/12/2026)

Phần còn lại của lỗi Missing → Action trên Sakuna (22 câu test) không phải do ngưỡng hành động: dò `ACTION_SAME_SIM`
0,55–0,85 trên val không đổi kết quả. Nguyên nhân: PM **thiếu hẳn dòng** cho 1 hành động (`missing_rule`) hoặc dòng đó
sai/thiếu tài nguyên (`incorrect_resource`, `missing_resource`) → hành động đó được ghép vào dòng của **hành động khác
đã khớp đúng** ("modify" ghép vào dòng "access") → báo nhầm Action Conflict.

Sửa trong `weighted_aligner.py`: ghép 2 lượt. Dòng PM là lựa chọn tốt nhất **và khớp đúng hành động** (≥ `ACTION_SAME_SIM`)
của 1 entity thì thuộc về entity đó; entity có hành động khác chỉ được ghép vào các dòng chưa ai nhận → không còn dòng
nào → Missing Permission. Trường hợp PM đổi hành động thật (dòng "update" thay cho "edit", không entity nào khớp đúng
"update") vẫn ra Action Conflict. Kiểm trên val trước:

| Pipeline (v5) | val | val Sakuna | test | test Sakuna | test_core |
|---|---|---|---|---|---|
| trước (mục 10.10) | 92,9% (F1 0,927) | 79,5% | 90,7% (F1 0,906) | 74,0% | 94,0% |
| **sau** | **94,9% (F1 0,947)** | **87,3%** | **92,5% (F1 0,926)** | **80,8%** | 94,0% |

Sakuna test theo lớp: Normal 0,74 · Missing 0,83 · Action 0,80 · Effect 0,88 · Condition 0,80.

### 10.12. Tách động từ trong RESOURCE, thử DeBERTa-large, bảng ablation (17/12/2026)

**Tách động từ trong RESOURCE** (`normalize_spans.split_verb_in_resource`). Lỗi RESOURCE hay gặp nhất trên 397 câu đã
rà là model gộp cả vế động từ thứ hai vào tài nguyên: "access controls **and understand** contractual obligations",
"event budget **and track** expenses". Luật: trong 1 RESOURCE, chỗ nối ", " / "and" / "or" mà theo sau là động từ
quyền (và còn chữ phía sau) → tách thành RESOURCE + ACTION + RESOURCE. Không tách danh từ nối nhau ("hardware and
software resources") vì chính nhãn đã rà cũng không thống nhất chỗ này (29 cụm để chung, 23 cụm tách).

Áp ở 2 chỗ: hậu xử lý output model (`DeBERTaExtractor._bio_to_spans`) và bước 4 của `normalize_spans` khi dựng dữ liệu.
Lý do phải dựng lại dữ liệu: áp riêng ở model thì pipeline tụt (test 92,5% → 91,7%) — 11 câu đổi kết quả đều là mẫu
silver có dòng PM hỏng sinh từ nhãn cũ ("User | read | **Data And Modify The Schema**", "User | access | **Market Data
And Export Leads**"); model trích đúng lại bị chấm sai. Dựng lại: không câu nào đổi tập, không nhãn xung đột nào đổi;
617 mẫu được sửa dòng PM (69 ở test), 233 câu BIO đổi nhãn. Model chưa train lại trên nhãn mới.

Kết quả (v5 + hậu xử lý, dữ liệu dựng lại): trích xuất 397 câu micro 0,887 → **0,907** (RESOURCE 0,758 → **0,810**,
ACTION 0,957 → 0,972); pipeline val 94,8%, test 92,4% (F1 0,925), Sakuna 80,8%, test_core 94,0% — ngang trước khi tách.

**DeBERTa-v3-large** (435M tham số, Kaggle T4, 5 epoch, batch 8, lr 1e-5, ~30 phút, val F1 0,971 so với 0,960):

| | v5 base | large |
|---|---|---|
| Trích xuất 397 câu (micro / RESOURCE / CONDITION) | **0,907** / **0,810** / 0,724 | 0,904 / 0,798 / **0,754** |
| Pipeline val / val Sakuna | 94,8% / **87,3%** | 94,9% / 85,0% |
| Pipeline test / test Sakuna / test gold-projected | 92,4% / 80,8% / 86,7% | **92,8%** / 80,8% / **90,4%** |
| test_core | 94,0% | 94,0% |
| Kích thước / RAM khi chạy | 0,7 GB / ~1,2 GB | 1,7 GB / ~3 GB |

Không hơn rõ (val Sakuna tụt 2,3 điểm, trích xuất ngang), nặng gấp ~2,5 lần, container ml giới hạn 1,5 GB → **giữ
base**. Model large để ở `data/models/deberta-large` (không commit).

**Bảng ablation — đóng góp của từng bước** (pipeline, cùng reasoner đã dò ngưỡng; dòng 2–5 đo trên phiên bản dữ liệu
trước khi chuẩn hóa nhãn, test 1.342 mẫu):

| # | Cấu hình | test | Sakuna (369) | test_core (200) | Trích xuất 397 câu đã rà |
|---|---|---|---|---|---|
| 1 | Trích bằng luật (không DeBERTa) | 50,6% | 31,2% | 85,5% | – |
| 2 | DeBERTa v2, 1 quyền/câu | 82,8% | 51,2% | – | – |
| 3 | + trích nhiều quyền mỗi câu | 87,1% | 68,0% | – | – |
| 4 | + model v4 (lặp câu nhãn tác giả ×3) | 87,9% | 70,5% | – | – |
| 5 | + vai trò riêng từng quyền, cắt tài nguyên tại chỗ ngắt vế | 89,3% | 70,2% | 94,5% | 0,850 |
| 6 | + chuẩn hóa ranh giới nhãn train → v5 | 89,6% | 69,6% | 94,0% | 0,883 |
| 7 | + aligner: lỗi sai chủ thể → Missing | 90,7% | 74,0% | 94,0% | 0,883 |
| 8 | + hậu xử lý CONDITION | 90,7% | 74,0% | 94,0% | 0,887 |
| 9 | + aligner: không mượn dòng PM của hành động khác | 92,5% | 80,8% | 94,0% | 0,887 |
| 10 | + tách động từ trong RESOURCE, dựng lại dữ liệu (**hiện tại**) | **92,4%** | **80,8%** | **94,0%** | **0,907** |
| – | (thử) thay bằng DeBERTa-large | 92,8% | 80,8% | 94,0% | 0,904 |

Bước đóng góp nhiều nhất: dùng DeBERTa thay luật (1 → 2), trích nhiều quyền (2 → 3) và 2 sửa ở aligner (6 → 9, Sakuna
+11 điểm). Bước 6, 8, 10 chủ yếu nâng chất lượng trích xuất (điều kiện / tài nguyên hiển thị trong giải thích), ít
đổi kết quả phát hiện xung đột. 3 seed (mục 10.10): dao động test ± 0,1, Sakuna ± 0,4 điểm.

### 10.13. So sánh với LLM (Qwen2.5-7B-Instruct) (17/12/2026)

Câu hỏi hay gặp: "sao không đưa thẳng câu yêu cầu + ma trận phân quyền cho LLM?". Baseline: **Qwen2.5-7B-Instruct**
(mã nguồn mở, chạy offline như hệ của đề tài; fp16 trên 2 GPU T4 Kaggle, ~25 phút cho 2 cách hỏi). Prompt mô tả 6 nhãn
và cột của PM, yêu cầu trả đúng tên nhãn, sinh tham lam (greedy), 8 token. 2 cách: **zero-shot** và **few-shot** (6 ví dụ
từ tập train, mỗi nhãn 1, ưu tiên nhãn Sakuna / nhãn tác giả). Notebook: `colab/llm_baseline_kaggle.ipynb`; dự đoán:
`data/processed/llm_baseline/`; chấm: `python -m accheck_ml.training.score_llm_baseline` (cùng nhóm mẫu như
`evaluate_dataset`, kèm kiểm định McNemar từng mẫu với hệ). Đáp án không đọc được (27 câu few-shot trả "Role Conflict")
tính là sai.

| Tập | Qwen-7B zero-shot | Qwen-7B few-shot | **Hybrid-ACCheck** | McNemar (few-shot vs hệ) |
|---|---|---|---|---|
| test_core (200) | 70,0% (F1 0,386) | 72,0% (F1 0,400) | **94,0%** (F1 0,882) | p = 1,6e-8 |
| test (1.341) | 38,9% (F1 0,318) | 47,5% (F1 0,405) | **92,4%** (F1 0,925) | p < 1e-100 |
| ↳ Sakuna source-verdict (369) | 49,6% (F1 0,461) | 49,1% (F1 0,452) | **80,8%** (F1 0,812) | p = 2,8e-18 |
| ↳ gold-projected (83) | 45,8% | 45,8% | **86,7%** | p = 8,6e-8 |
| ↳ requirement / story | 40,1% / 36,3% | 43,5% / 56,8% | **89,7% / 98,5%** | |

Trên Sakuna (nhãn độc lập với luật của đề tài — phép so công bằng nhất), hệ đúng mà LLM sai 147 mẫu, ngược lại 30 mẫu.
LLM yếu nhất ở Action Conflict (F1 0,00–0,28) và Missing Permission (0,14–0,37): zero-shot nghiêng hẳn về Missing
(729/1.541 dự đoán); ma trận có cả dòng của yêu cầu khác (như thực tế) nên LLM phải tự tìm dòng liên quan — đúng phần
aligner của đề tài làm tường minh.

Giới hạn của phép so: chỉ 1 LLM cỡ 7B, prompt viết 1 lần không tinh chỉnh. LLM lớn thương mại (Claude, GPT) nhiều
khả năng cao hơn đáng kể nhưng cần trả phí API, gửi dữ liệu ra ngoài và không giải thích được từng bước; chưa đo.

### 10.14. Nhiều vai trò cùng chủ ngữ, gộp tài nguyên bị tách (17/12/2026)

Phân tích 90 lỗi trên **val** (không nhìn test). Hai nguyên nhân chung, sửa bằng luật tổng quát:

1. **Vai trò nối nhau** ("Farm managers and assistant farm managers can …", "An LHCP, patient and representative
   can …"): trước đây chỉ giữ vai trò gần hành động nhất nên bỏ sót chủ thể kia. `entity_grouping.coordinated_roles`
   nhận các ROLE liền nhau chỉ cách bởi and/or/dấu phẩy; `expand_roles` nhân mỗi quyền theo từng vai trò (tối đa
   8 entity). Áp cho cả extractor lẫn `build_expanded_dataset` (PM mẫu nhiễu): dựng lại dữ liệu, 159 mẫu có thêm
   dòng PM (131 train / 10 val / 18 test), **0 nhãn và 0 phép chia thay đổi**.
   Kèm theo, ở aligner luật "PM cấp hành động cho vai trò khác → thiếu quyền" (10.10) chỉ tính vai trò **không phải
   chủ thể nào trong câu**: dòng "Senior Agronomist | modify" là của đồng chủ thể, không biến lỗi đổi hành động
   của "Farm Manager" thành thiếu quyền.
2. **Tài nguyên bị tách đôi**: model đôi khi mở span RESOURCE mới giữa cụm danh từ ("view a [previously created]
   [lab procedure]", "[my] [posted bed spaces]") → bộ ghép chỉ lấy mảnh đầu → báo nhầm thiếu quyền.
   `merge_adjacent_resources` gộp hai mảnh chỉ cách nhau khoảng trắng và bỏ "and/or" thừa cuối tài nguyên.

| (model v5 không đổi) | val | val Sakuna | test | test Sakuna | gold-projected (test) | test_core |
|---|---|---|---|---|---|---|
| trước (10.12) | 94,8 | 87,3 | 92,4 | 80,8 | 86,7 | 94,0 |
| + vai trò nối nhau | 95,3 | 88,9 | | | | |
| + gộp tài nguyên | **95,6** | **89,5** | **93,4** | **83,7** [79,9–87,5] | **88,0** | 94,0 |

Test chỉ chạy 1 lần sau khi chốt trên val. Test macro-F1 0,933; requirement 91,1%, story 98,8%. Trích xuất trên
397 câu đã rà: micro 0,908, RESOURCE 0,812 (không giảm). Không sửa: "manager **and above**" (Sakuna coi "Above"
là vai trò) và các ca PM của Sakuna bỏ sót hành động trong câu ("modify and save" nhưng PM chỉ có modify).

**Train lại trên nhãn mới (v6, Kaggle kernel v12, cùng cấu hình v5: base, 4 epoch, lr 3e-5, seed 42).** Nhãn train
sau bước tách động từ (10.12, 233 nhãn đổi). So trên val, cùng hậu xử lý 10.14:

| | val | val Sakuna | gold-projected (val) | trích xuất micro | RESOURCE | CONDITION |
|---|---|---|---|---|---|---|
| v5 (đang dùng) | **95,6** | **89,5** | 92,7 | **0,908** | 0,812 | **0,724** |
| v6 | 95,2 | 88,4 | 92,7 | 0,904 | 0,814 | 0,667 |

v6 không tốt hơn (chênh lệch cỡ dao động giữa các seed, 10.10; riêng CONDITION thấp hơn rõ) → **giữ v5**, không chạy
v6 trên test. Hậu xử lý tách động từ ở lúc suy luận đã bù phần lớn lợi ích của việc sửa nhãn train.
