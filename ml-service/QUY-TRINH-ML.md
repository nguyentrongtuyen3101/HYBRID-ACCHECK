# ml-service: từ dữ liệu đến huấn luyện, và luồng hoạt động end-to-end

ml-service nhận một User Story (kèm tiêu chí chấp nhận, AC) và ma trận phân quyền của dự án, trả về danh sách xung đột
kèm lời giải thích. Đây là gói Python `accheck-ml` (FastAPI, cổng 8001). Service không có cơ sở dữ liệu, và chỉ
api-service được gọi tới nó (header `X-Internal-Token`).

Có hai vòng đời tách biệt:

| Vòng đời | Chạy ở đâu, khi nào | Kết quả |
|---|---|---|
| **Xây dựng mô hình** (ngoại tuyến) | Dòng lệnh trên máy phát triển, khi có dữ liệu mới | Thư mục checkpoint `data/models/deberta-extractor` |
| **Phục vụ** (trực tuyến) | Trong container `ml`, mỗi lần BA chạy phân tích | Xung đột + giải thích + `model_version` |

> **Trạng thái hiện tại:** repo chưa có checkpoint DeBERTa, nên bước trích xuất đang chạy bằng bộ luật regex dự phòng.
> `model_version` hiện là `rule-based+all-MiniLM-L6-v2`. Chạy bước 2 và 3 bên dưới là có checkpoint.

---

## 1. Quy trình xây dựng mô hình

```mermaid
flowchart LR
    A[1. Thu thập dữ liệu<br/>data/raw] --> B[Dataset 200 mẫu<br/>có nhãn xung đột]
    B --> C[2. Gán nhãn BIO<br/>accheck-ml-labels]
    C --> D[3. Huấn luyện DeBERTa<br/>accheck-ml-train]
    D --> E[4. Đánh giá<br/>accheck-ml-eval]
    E -->|đạt| F[5. Triển khai<br/>restart ml-service]
    E -->|chưa đạt| C
    F --> G[BA dùng hệ thống,<br/>đánh giá xung đột]
    G -->|Admin xuất dataset| B
```

Chỉ bước trích xuất thực thể (DeBERTa) cần huấn luyện. SBERT dùng mô hình có sẵn, còn căn chỉnh, suy luận và giải thích
là luật tường minh, không học từ dữ liệu.

### Bước 1. Thu thập dữ liệu

| File | Nội dung | Số lượng |
|---|---|---|
| `data/raw/user_stories_ecommerce.json` | User Story thương mại điện tử (`ID`, `Project`, `Connextra`, `Acceptance Criteria`) | 307 |
| `data/raw/user_stories_cms.json` | User Story hệ quản trị nội dung (CMS) | 34 |
| `data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json` | Dataset dùng để huấn luyện và đánh giá | 200 mẫu |

Dataset 200 mẫu gồm 76 mẫu lấy từ nguồn `cruise-ac` và 124 mẫu tự xây dựng, trong đó 30 mẫu có AC. Mỗi mẫu là một
story cùng ma trận phân quyền và nhãn đúng:

```json
{
  "id": "AC_001",
  "source_id": "ecommerce#897",
  "user_story": "As a customer, I would like to see related products on title detail pages ...",
  "acceptance_criteria": ["Display next to the texts", "..."],
  "permission_matrix": [
    { "role": "Customer", "action": "see", "resource": "Related Products",
      "effect": "Allow", "condition": null, "scope": "own" }
  ],
  "conflict_label": "Normal",
  "notes": "PM khớp với nội dung US/AC.",
  "origin": "cruise-ac"
}
```

Phân bố nhãn:

| Nhãn | Số mẫu |
|---|---|
| Normal | 138 |
| Effect Conflict | 16 |
| Action Conflict | 14 |
| Scope Conflict | 12 |
| Missing Permission | 10 |
| Condition Conflict | 10 |

### Bước 2. Gán nhãn BIO cho DeBERTa

DeBERTa học theo kiểu phân loại từng token (giống bài toán nhận dạng thực thể có tên, NER). Mỗi token được gắn một trong
13 nhãn: `O`, cùng `B-`/`I-` cho 6 loại thực thể `ROLE`, `ACTION`, `RESOURCE`, `SCOPE`, `CONDITION`, `EFFECT`.

```bash
accheck-ml-labels --dataset data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json \
                  --output  data/processed/bio_token_labels.json
```

Đầu ra `bio_token_labels.json` gồm `label_list` (13 nhãn), `num_records` (300) và `records`. Mỗi bản ghi có dạng
`{ id, text, tokens[], labels[] }`. Ví dụ: `["As","a","customer",...]` ↔ `["O","O","B-ROLE",...]`.

> Nhãn BIO được sinh **tự động bằng regex** (nhãn bạc, weak supervision), không phải người gán tay. Nên rà và sửa tay
> một phần trước khi huấn luyện để mô hình học được hơn bộ luật, và để có tập đánh giá sạch.

### Bước 3. Huấn luyện DeBERTa

```bash
cd ml-service && source .venv/bin/activate
pip install -e ".[train]"
accheck-ml-train --bio-file data/processed/bio_token_labels.json \
                 --output-dir data/models/deberta-extractor \
                 --epochs 10 --batch-size 8 --lr 1e-5
```

| Tham số | Giá trị mặc định | Ghi chú |
|---|---|---|
| `--model` | `microsoft/deberta-v3-base` | mô hình nền |
| `--epochs` / `--batch-size` / `--lr` | 10 / 8 / 1e-5 | |
| `--max-length` | 128 | token tối đa mỗi câu |
| `--seed` | 42 | để chạy lại ra cùng kết quả |
| `--include-ac` | tắt | bật để dùng thêm câu AC |
| `--cpu` | tắt | ép chạy CPU khi không có GPU |

Script chỉ lấy các câu story có ít nhất một thực thể (168 bản ghi), rồi chia 85/15: khoảng 142 câu để huấn luyện và
26 câu để kiểm định. Hàm mất mát là cross-entropy có trọng số theo lớp (chặn trên 20), vì nhãn `O` chiếm đa số.
Checkpoint được chọn theo F1 của seqeval trên tập kiểm định và lưu vào `data/models/deberta-extractor`.

### Bước 4. Đánh giá

```bash
accheck-ml-eval --dataset data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json
```

Lệnh chạy **toàn bộ pipeline** trên từng mẫu, rồi so loại xung đột dự đoán với `conflict_label`. Kết quả in ra:

- ma trận nhầm lẫn 6 × 6 (Normal + 5 loại xung đột);
- precision, recall, F1 của từng loại;
- macro-F1 và accuracy.

Cần ghi lại ít nhất accuracy, macro-F1 và loại xung đột nào bị nhầm nhiều nhất. Lưu ý: script chỉ chấm xung đột
**đầu tiên** hệ thống trả về cho mỗi mẫu.

### Bước 5. Triển khai

1. Đặt checkpoint vào `ml-service/data/models/deberta-extractor`. Thư mục này được mount vào container
   (`../ml-service/data/models:/srv/data/models`), nên không cần build lại image.
2. Nạp DeBERTa tốn thêm RAM: đặt `ML_MEM_LIMIT=2g` trong `reqsentinel/.env`.
3. Khởi động lại ml-service: `docker restart reqsentinel-ml-1`, hoặc `./reqsentinel/up.sh`.
4. Kiểm tra `GET http://localhost:8000/api/v1/health`: `extractor` phải đổi từ `rule-based` sang DeBERTa, và
   `model_version` có dạng `deberta@<thời điểm checkpoint>+all-MiniLM-L6-v2`.

Biến môi trường chính (`ml-service/.env.example`):

| Biến | Mặc định | Ý nghĩa |
|---|---|---|
| `INTERNAL_TOKEN` | — | phải trùng `ML_SERVICE_TOKEN` của api-service |
| `DEBERTA_MODEL_DIR` | `data/models/deberta-extractor` | không có thư mục này thì dùng bộ luật regex |
| `SBERT_MODEL_NAME` | `sentence-transformers/all-MiniLM-L6-v2` | tự tải khoảng 90 MB ở lần chạy đầu |
| `ALIGNMENT_THRESHOLD` | 0.55 | dưới ngưỡng này thì coi là Missing Permission |
| `ROLE_WEIGHT` / `ACTION_WEIGHT` / `RESOURCE_WEIGHT` | 0.35 / 0.35 / 0.30 | trọng số căn chỉnh |
| `WARMUP_ON_STARTUP` | true | chạy thử pipeline khi khởi động để request đầu không chậm |
| `MODEL_VERSION` | tự sinh | ghi đè nhãn phiên bản mô hình |
| `ML_THREADS` (compose) | 2 | số luồng torch |

---

## 2. Bên trong một lần phân tích (pipeline 6 bước)

| # | Bước | Làm gì | Mã nguồn |
|---|---|---|---|
| 1 | Trích xuất | Lấy vai trò, hành động, tài nguyên, hiệu lực, phạm vi, điều kiện từ story và từng AC (DeBERTa, thiếu thì dùng regex); chỉ giữ thực thể có đủ vai trò + hành động + tài nguyên | `services/extractor/` |
| 2 | Chuẩn hóa | SBERT nhúng riêng vai trò, hành động, tài nguyên thành vector 384 chiều | `services/normalizer/sbert_normalizer.py` |
| 3 | Căn chỉnh | Ghép mỗi thực thể với dòng ma trận có điểm cao nhất: `0.35·cos(vai trò) + 0.35·cos(hành động) + 0.30·cos(tài nguyên)` | `services/aligner/weighted_aligner.py` |
| 4 | ACRG | Dựng đồ thị vai trò → hành động → tài nguyên bằng networkx | `services/acrg/graph.py` |
| 5 | Suy luận | Luật theo thứ tự: điểm < 0.55 → Missing; hiệu lực khác → Effect; phạm vi khác → Scope; ma trận có điều kiện mà story không có → Condition; hành động khác → Action; không lỗi → Normal | `services/reasoner/symbolic_reasoner.py` |
| 6 | Giải thích | Ghép lời giải thích từ mẫu câu, kèm bằng chứng từ story và từ ma trận | `services/explainer/rule_explainer.py` |

Học máy (bước 1–3) chỉ để hiểu câu chữ. Kết luận (bước 4–6) do luật đưa ra, nên cùng đầu vào luôn cho cùng kết quả.

---

## 3. Luồng end-to-end: ml-service được gọi lúc nào

| Thời điểm | Ai gọi | Chuyện gì xảy ra |
|---|---|---|
| Container khởi động | — | Nạp DeBERTa (nếu có) + SBERT vào RAM một lần, chạy thử pipeline (warmup). Mất 1–2 phút ở lần đầu. |
| Mỗi 10 giây | Docker healthcheck | `GET /health`; báo sẵn sàng sau tối đa 120 giây |
| Khi mở trang / header kiểm tra trạng thái | api-service (`/api/v1/health`) | Hỏi `GET /health` với timeout 3 giây; ml tắt thì giao diện hiện "ML offline" |
| BA bấm **Chạy phân tích** cho 1 story | api-service | Gọi `POST /v1/analyze` một lần (sơ đồ bên dưới) |
| BA chạy **phân tích cả dự án** | worker trong api-service | Gọi `POST /v1/analyze` lần lượt cho từng story |

ml-service **không** được gọi khi sửa story, sửa ma trận, xử lý xung đột, xem báo cáo hay độ phủ. Các màn hình đó đọc kết
quả đã lưu trong database.

### 3.1. Phân tích một User Story

```mermaid
sequenceDiagram
    actor BA as BA (editor)
    participant Web as web-app
    participant API as api-service
    participant DB as PostgreSQL
    participant ML as ml-service
    participant MQ as RabbitMQ → notification-service

    BA->>Web: Bấm "Chạy phân tích"
    Web->>API: POST /projects/{id}/check
    API->>DB: Kiểm quyền editor, đọc story + AC + ma trận + từ điển
    API->>API: Thay từ đồng nghĩa bằng tên chuẩn (từ điển dự án)
    API->>DB: Lưu phiên bản ma trận nếu checksum đổi
    API->>ML: POST /v1/analyze (X-Internal-Token, timeout 120 giây)
    ML->>ML: Trích xuất → SBERT → căn chỉnh → ACRG → luật → giải thích
    ML-->>API: conflicts, extracted_entities, alignment_results, model_version
    API->>DB: Lưu lần chạy + thực thể + xung đột (một transaction)
    API->>DB: Đồng bộ conflict issue theo dấu vân tay (tạo mới / mở lại / tự đóng)
    API->>DB: Ghi sự kiện vào outbox
    API-->>Web: Kết quả: nhất quán hoặc danh sách xung đột
    DB-->>MQ: Outbox relay phát sự kiện (nếu có)
```

Khi lỗi:
- ml-service không chạy hoặc quá 120 giây: api-service trả **503 `analysis_unavailable`**.
- ml-service từ chối dữ liệu (lỗi 4xx): api-service trả **422 `analysis_rejected`**.

Các chức năng khác vẫn dùng bình thường trong lúc ml-service lỗi.

### 3.2. Phân tích cả dự án (job nền)

```mermaid
sequenceDiagram
    actor BA as BA (editor)
    participant Web as web-app
    participant API as api-service
    participant W as Worker (trong api-service)
    participant ML as ml-service
    participant N as notification-service

    BA->>Web: Bấm "Phân tích cả dự án"
    Web->>API: POST /projects/{id}/analysis-jobs
    API-->>Web: Job "queued" (đã có job chạy thì 409)
    loop mỗi 2 giây
        W->>W: Nhận job đang chờ trong DB (FOR UPDATE SKIP LOCKED)
    end
    loop từng User Story
        W->>ML: POST /v1/analyze
        ML-->>W: Kết quả
        W->>W: Lưu lần chạy, đồng bộ xung đột, cập nhật processed/failed
        W-)N: analysis.job_progress (qua outbox → RabbitMQ)
        N-)Web: Socket.IO "job:progress" → thanh tiến độ
    end
    W-)N: analysis.job_finished
    N-)Web: Thông báo "Phân tích xong" + tải lại danh sách job
```

- Story lỗi được đếm vào `failed`, job chạy tiếp. Cả job chỉ thất bại khi mọi story đều lỗi.
- Giao diện bỏ qua tín hiệu tiến độ tới sai thứ tự, và hỏi lại máy chủ mỗi 5 giây khi có job chạy.

---

## 4. Vòng phản hồi: từ đánh giá của BA tới lần huấn luyện sau

1. BA xử lý xung đột trên giao diện: **Đã ghi nhận**, **Đã xử lý** hoặc **Báo nhầm**.
2. Admin vào trang Quản trị → **Xuất dataset** (`GET /admin/dataset/export`). Story được coi là đã đánh giá khi có
   xung đột được ghi nhận, báo nhầm, hoặc được người (không phải hệ thống) đánh dấu đã xử lý.
   - Mọi xung đột của story đều là báo nhầm → nhãn `Normal`.
   - Còn lại → nhãn là loại xung đột đó.
3. File JSON xuất ra **cùng định dạng** với `data/processed/*.json`, nên gộp thẳng vào dataset.
4. Chạy lại bước 2 → 3 → 4. So chỉ số với lần trước; tốt hơn mới triển khai (bước 5).
5. Mỗi lần chạy đều lưu `model_version`, nên so được kết quả giữa các phiên bản mô hình. Trang Quản trị cũng thống kê
   số lần chạy theo từng phiên bản.

---

## 5. Lệnh nhanh

```bash
cd ml-service
python3.12 -m venv .venv && source .venv/bin/activate        # Windows (Git Bash): py -3.12 -m venv .venv && source .venv/Scripts/activate
pip install torch --index-url https://download.pytorch.org/whl/cpu
pip install -e ".[dev,train]"

# gán nhãn BIO → huấn luyện → đánh giá
accheck-ml-labels --dataset data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json --output data/processed/bio_token_labels.json
accheck-ml-train  --bio-file data/processed/bio_token_labels.json --output-dir data/models/deberta-extractor --epochs 10 --batch-size 8 --lr 1e-5
accheck-ml-eval   --dataset data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json

# triển khai checkpoint mới
cd .. && docker restart reqsentinel-ml-1
curl -s http://localhost:8000/api/v1/health                   # xem extractor + model_version

# chạy ml-service riêng khi phát triển (Swagger: http://localhost:8001/docs)
cd ml-service && accheck-ml-serve
pytest
```
