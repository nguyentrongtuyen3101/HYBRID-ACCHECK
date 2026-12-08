# Công nghệ sử dụng trong đồ án ReqSentinel (Hybrid-ACCheck)

Hệ thống gồm 4 dịch vụ, mỗi dịch vụ dùng ngôn ngữ hợp với kiểu việc nó làm. Chúng nói chuyện với nhau qua HTTP và
RabbitMQ, cùng dùng PostgreSQL, và chạy bằng Docker Compose chỉ với một lệnh. Phiên bản ghi trong tài liệu này lấy từ
`go.mod`, `package.json`, `pyproject.toml` và các Dockerfile của repo.

| Dịch vụ | Ngôn ngữ | Công nghệ chính | Việc chính |
|---|---|---|---|
| web-app | JavaScript | Vue 3, Vite, nginx | giao diện người dùng |
| api-service | Go 1.26 | net/http, pgx, JWT, RabbitMQ | nghiệp vụ, dữ liệu, phân quyền, job nền, phát sự kiện |
| ml-service | Python 3.12 | FastAPI, PyTorch, Transformers, Sentence-Transformers | pipeline phân tích Hybrid-ACCheck |
| notification-service | TypeScript (Node.js 22) | Express, Socket.IO, Nodemailer | thông báo thời gian thực, email |
| Hạ tầng | — | PostgreSQL 16 / Supabase, RabbitMQ 3, Docker Compose | lưu trữ, hàng đợi sự kiện, triển khai |

---

## 1. Kiến trúc chung và lý do

| Lựa chọn | Lý do |
|---|---|
| **Tách 4 dịch vụ** thay vì một khối | Mỗi phần có kiểu tải khác nhau. ml-service nặng RAM, cần khởi động lại khi đổi mô hình. notification-service giữ nhiều kết nối WebSocket. api-service là nơi duy nhất ghi dữ liệu nghiệp vụ. Tách ra thì phần thông báo hay phần ML gặp sự cố cũng không làm hỏng thao tác nghiệp vụ. |
| **Mỗi dịch vụ một ngôn ngữ phù hợp** | Python có hệ sinh thái học máy; Go mạnh về xử lý đồng thời và ra một file chạy duy nhất; Node.js hợp với nhiều kết nối, ít tính toán. |
| **Clean Architecture** (domain → use case → adapter) cho cả 3 backend | Luật nghiệp vụ không phụ thuộc HTTP hay SQL, nên kiểm thử được mà không cần database, và thay hạ tầng (Excel → Jira, RabbitMQ → hàng đợi khác) mà không sửa logic. |
| **Giao tiếp:** HTTP đồng bộ cho phân tích, RabbitMQ bất đồng bộ cho thông báo | Phân tích một story cần trả kết quả ngay. Thông báo, email chậm hay lỗi không được làm chậm thao tác của người dùng. |
| **Transactional outbox** | Ghi dữ liệu và sự kiện trong cùng một transaction, rồi mới phát lên RabbitMQ. Tránh cả mất thông báo lẫn báo cho việc chưa từng xảy ra. |

---

## 2. api-service (Go)

| Công nghệ | Phiên bản | Dùng để | Vì sao chọn |
|---|---|---|---|
| **Go** | 1.26 | toàn bộ dịch vụ nghiệp vụ | biên dịch ra một file chạy duy nhất, khởi động nhanh, ít RAM (giới hạn container chỉ 256 MB). goroutine giúp chạy API, worker phân tích nền và outbox relay trong cùng một tiến trình. |
| **net/http** (thư viện chuẩn) | — | định tuyến, máy chủ HTTP | từ Go 1.22, router chuẩn đã hiểu phương thức và tham số đường dẫn (`POST /projects/{id}/check`), nên không cần Gin hay Echo: ít phụ thuộc, ít thứ phải cập nhật. |
| **pgx** | v5.11 | kết nối PostgreSQL, connection pool | driver PostgreSQL nhanh và đầy đủ nhất cho Go. Hỗ trợ kiểu ENUM, jsonb, advisory lock. Viết SQL trực tiếp nên kiểm soát được các câu khó như `FOR UPDATE SKIP LOCKED`. Transaction truyền qua context. |
| **golang-jwt** | v5.3 | ký và kiểm tra JWT (HS256) | thư viện JWT phổ biến nhất của Go. Có thể ép đúng thuật toán, chặn kiểu tấn công `alg=none`. |
| **golang.org/x/crypto** (bcrypt) | v0.58 | băm mật khẩu | bcrypt có salt riêng cho từng mật khẩu, cố ý chạy chậm để chống dò; gói chính thức của nhóm Go. |
| **amqp091-go** | v1.16 | phát sự kiện lên RabbitMQ | client AMQP chính thức do nhóm RabbitMQ duy trì. Hỗ trợ publisher confirm, nên biết chắc broker đã nhận sự kiện. |
| **excelize** | v2.11 | nhập User Story, ma trận từ Excel; xuất báo cáo nhiều sheet | thư viện đọc ghi .xlsx mạnh nhất cho Go, không cần Office. BA vốn làm việc bằng Excel nên giữ được thói quen. |
| **go:embed** + migration tự viết | — | tạo, nâng cấp bảng khi khởi động | file SQL nằm sẵn trong file chạy; `pg_advisory_lock` để nhiều bản sao khởi động cùng lúc không chạy migration hai lần. |
| **Image distroless** (`static-debian12:nonroot`) | — | image chạy thật | image chỉ chứa file chạy, không có shell hay trình quản lý gói, chạy bằng user không phải root. Nhỏ, ít bề mặt tấn công. |

---

## 3. ml-service (Python): phần chi tiết

### 3.1. Vai trò

ml-service chạy pipeline **Hybrid-ACCheck** 6 bước:

1. Trích xuất thực thể (DeBERTa, dự phòng bằng regex)
2. Chuẩn hóa ngữ nghĩa (SBERT)
3. Căn chỉnh với ma trận phân quyền
4. Dựng đồ thị ACRG
5. Suy luận theo luật
6. Sinh lời giải thích

Dịch vụ **không lưu trạng thái**. Mô hình được nạp một lần khi khởi động; mỗi request chỉ là một phép tính, kết quả trả
về để api-service tự lưu. Huấn luyện và đánh giá chạy ngoại tuyến bằng dòng lệnh, tách khỏi dịch vụ đang chạy.

### 3.2. Công nghệ phục vụ (cài trong image)

| Công nghệ | Phiên bản tối thiểu | Dùng để | Vì sao chọn |
|---|---|---|---|
| **Python** | 3.12 | ngôn ngữ của ml-service | toàn bộ hệ sinh thái học máy (PyTorch, Hugging Face) là Python. Bản 3.12 được PyTorch hỗ trợ đầy đủ; bản 3.13 trở lên thì chưa. |
| **FastAPI** | 0.115 | API `POST /v1/analyze`, `GET /health` | nhanh (ASGI), tự kiểm tra dữ liệu vào ra bằng Pydantic, tự sinh tài liệu Swagger ở `/docs` để thử API mà không cần viết client. |
| **Uvicorn** | 0.34 | máy chủ ASGI chạy FastAPI | máy chủ chuẩn đi kèm FastAPI. Chạy 1 worker, vì mỗi worker giữ một bản mô hình riêng trong RAM. |
| **Pydantic** v2 + **pydantic-settings** | 2.10 / 2.7 | schema request/response; đọc cấu hình từ biến môi trường | khai báo kiểu một lần, vừa kiểm tra vừa ra tài liệu. Ngưỡng, trọng số, đường dẫn mô hình đổi bằng biến môi trường mà không sửa mã. |
| **PyTorch** (bản CPU) | 2.1 | chạy mô hình DeBERTa và SBERT | nền tảng mà Transformers và Sentence-Transformers chạy trên. Image dùng bản CPU (khoảng 200 MB thay vì vài GB của bản CUDA), vì máy chủ không bắt buộc có GPU. |
| **Transformers** (Hugging Face) | 4.45 | nạp và chạy DeBERTa cho phân loại token | chuẩn công nghiệp để dùng mô hình Transformer. `AutoModelForTokenClassification` dùng chung cho cả huấn luyện lẫn suy luận. |
| **Sentence-Transformers** | 3.3 | sinh vector nhúng câu (SBERT) | API gọn: `encode()` ra vector đã chuẩn hóa. Có sẵn hàng trăm mô hình đã huấn luyện cho bài toán so nghĩa. |
| **SentencePiece**, **protobuf** | — | tokenizer của DeBERTa-v3 | DeBERTa-v3 dùng tokenizer SentencePiece; thiếu hai gói này thì không nạp được tokenizer. |
| **NetworkX** | 3.3 | dựng đồ thị ACRG (`MultiDiGraph`) | thư viện đồ thị chuẩn của Python, nhẹ, không cần cơ sở dữ liệu đồ thị riêng. MultiDiGraph cho phép nhiều cạnh có hướng giữa hai nút (cạnh từ story, từ ma trận, cạnh đã ghép). |
| **NumPy** | 1.26 | phép tính vector, cosine | nền tảng tính toán số của Python. |
| **Loguru** | 0.7 | ghi log có cấu trúc | cấu hình đơn giản, log dễ đọc khi gỡ lỗi pipeline. |

### 3.3. Mô hình học máy

#### DeBERTa-v3-base: trích xuất thực thể (bước 1)

| Mục | Chi tiết |
|---|---|
| Mô hình nền | `microsoft/deberta-v3-base` (khoảng 86 triệu tham số phần thân + 98 triệu tham số bảng từ vựng) |
| Bài toán | phân loại từng token (token classification), giống nhận dạng thực thể có tên (NER) |
| Nhãn | lược đồ BIO, 13 nhãn: `O` + `B-`/`I-` cho `ROLE`, `ACTION`, `RESOURCE`, `SCOPE`, `CONDITION`, `EFFECT` |
| Suy luận | độ dài tối đa 128 token, lấy argmax từng token, ghép B/I thành cụm. Có "not / cannot / must not" thì hiệu lực là Deny. Phạm vi quy về `own` / `assigned` / `all`. |
| Dự phòng | chưa có checkpoint, hoặc kết quả thiếu vai trò/hành động/tài nguyên, thì dùng bộ trích xuất regex (mẫu "As a X, I want to V R", bảng đồng nghĩa hành động, từ khóa phủ định, từ khóa phạm vi) |

**Vì sao chọn DeBERTa-v3:**

- **Disentangled attention:** DeBERTa tách riêng vector nội dung và vector vị trí khi tính attention. Bài toán này cần
  biết một từ đứng ở vai trò gì trong câu ("As a **customer**, I want to **view** …"), nên thông tin vị trí tương đối
  rất quan trọng.
- **Tiền huấn luyện kiểu ELECTRA** (bản v3): học hiệu quả hơn trên cùng lượng dữ liệu. Ở cùng cỡ base, DeBERTa-v3
  thường cho kết quả gán nhãn token tốt hơn BERT và RoBERTa.
- **Cỡ base vừa chạy được trên CPU:** bản large chính xác hơn nhưng nặng gấp khoảng 3 lần, không hợp máy chủ không GPU.

| Phương án khác | Vì sao không dùng |
|---|---|
| BERT-base / RoBERTa-base | cùng cỡ nhưng thường kém DeBERTa-v3 ở bài toán gán nhãn token |
| spaCy NER có sẵn | chỉ nhận loại thực thể chung (người, tổ chức…), không có ROLE/ACTION/SCOPE; muốn dùng cũng phải huấn luyện lại |
| Mô hình ngôn ngữ lớn (LLM) | kết quả thay đổi giữa các lần chạy, chậm và tốn chi phí, phải gửi đặc tả của khách ra dịch vụ ngoài |
| Chỉ dùng regex | rẻ, ổn định nhưng chỉ bắt được câu đúng khuôn; giữ lại làm phương án dự phòng |

#### all-MiniLM-L6-v2: so nghĩa (bước 2–3)

| Mục | Chi tiết |
|---|---|
| Mô hình | `sentence-transformers/all-MiniLM-L6-v2`: 6 lớp, khoảng 22 triệu tham số, vector 384 chiều, file khoảng 90 MB |
| Cách dùng | nhúng **riêng** vai trò, hành động, tài nguyên (chữ thường), vector chuẩn hóa về độ dài 1 nên cosine = tích vô hướng |
| Căn chỉnh | `score = 0,35·cos(vai trò) + 0,35·cos(hành động) + 0,30·cos(tài nguyên)`; điểm cao nhất < 0,55 → Missing Permission |
| Tối ưu | vector của từng chuỗi và của từng dòng ma trận được cache trong bộ nhớ, không tính lại |

**Vì sao chọn MiniLM:**

- **Nhẹ và nhanh trên CPU:** nhanh hơn nhiều lần so với `all-mpnet-base-v2` (khoảng 110 triệu tham số), trong khi các
  cụm cần so rất ngắn ("sales staff" và "sales employee").
- **Đã được huấn luyện cho đúng bài toán so nghĩa câu ngắn** trên hơn 1 tỉ cặp câu, dùng ngay không cần huấn luyện lại.
- **Nhúng riêng từng trường** thay vì cả câu, để biết lệch ở vai trò, hành động hay tài nguyên, và để đặt trọng số riêng
  cho từng trường.

**Vì sao vẫn cần từ điển thuật ngữ:** SBERT hiểu nghĩa chung, nhưng không biết quy ước riêng của từng dự án (ví dụ
"BA" là Business Analyst). api-service thay từ đồng nghĩa theo từ điển của dự án trước khi gửi sang ml-service: chắc
chắn thì dùng từ điển, mơ hồ thì để SBERT xử lý.

#### Bước 4–6: không phải học máy

| Bước | Công nghệ | Vì sao |
|---|---|---|
| ACRG | NetworkX | biểu diễn yêu cầu dạng đồ thị vai trò → hành động → tài nguyên, làm nền cho luật suy luận nhiều bước sau này (kế thừa vai trò, truy vết quyền) |
| Suy luận | luật Python thuần (`symbolic_reasoner.py`) | kết luận ổn định, chạy lại ra y hệt, chỉ ra được luật nào đã kích hoạt. Điều này bắt buộc để một xung đột được nhận ra qua nhiều lần chạy. |
| Giải thích | mẫu câu (`rule_explainer.py`) | không dùng mô hình sinh văn bản nên lời giải thích không "bịa", luôn kèm bằng chứng thật từ story và ma trận |

### 3.4. Công nghệ huấn luyện và đánh giá (chỉ cài khi train)

| Công nghệ | Phiên bản tối thiểu | Dùng để | Vì sao |
|---|---|---|---|
| **datasets** (Hugging Face) | 2.20 | nạp, chia tập huấn luyện / kiểm định | khớp trực tiếp với Transformers |
| **accelerate** | 0.30 | chạy huấn luyện trên CPU hoặc GPU với cùng một mã | không phải viết riêng cho từng loại phần cứng |
| **seqeval** | 1.2 | precision / recall / F1 theo **cụm thực thể** | thước đo chuẩn cho gán nhãn BIO: tính đúng cả cụm chứ không tính từng token lẻ |
| **evaluate** | 0.4 | gom chỉ số khi huấn luyện | đi kèm hệ sinh thái Hugging Face |
| **scikit-learn** | 1.5 | ma trận nhầm lẫn, precision / recall / F1 từng loại xung đột, macro-F1 | thư viện chuẩn cho chỉ số phân loại |

Các lựa chọn khi huấn luyện:

| Lựa chọn | Lý do |
|---|---|
| learning rate 1e-5, 10 epoch, batch 8 | dữ liệu nhỏ (khoảng 142 câu huấn luyện); learning rate thấp để không phá kiến thức đã tiền huấn luyện |
| cross-entropy có trọng số lớp (chặn trên 20) | nhãn `O` chiếm đa số; không đặt trọng số thì mô hình sẽ đoán `O` cho mọi token |
| chọn checkpoint theo F1 của seqeval | lấy bản tốt nhất trên tập kiểm định, không lấy bản cuối cùng |
| seed 42 | chạy lại ra cùng kết quả |
| chia 85/15 | đủ dữ liệu huấn luyện mà vẫn còn tập kiểm định |

Lệnh: `accheck-ml-labels` (sinh nhãn BIO) → `accheck-ml-train` → `accheck-ml-eval`. Chi tiết từng bước xem
[ml-service/QUY-TRINH-ML.md](../ml-service/QUY-TRINH-ML.md).

### 3.5. Kiểm thử và chất lượng mã

| Công nghệ | Dùng để |
|---|---|
| **pytest**, **pytest-asyncio** | kiểm thử pipeline và API. SBERT được thay bằng vector giả để test chạy nhanh, không phải tải mô hình 90 MB |
| **httpx** | gọi thử API FastAPI trong test |
| **ruff** | kiểm tra và định dạng mã Python, nhanh hơn flake8 + black cộng lại |

### 3.6. Vận hành ml-service

| Vấn đề | Cách xử lý | Lý do |
|---|---|---|
| Nạp mô hình chậm | nạp một lần khi khởi động, chạy thử pipeline (warmup) | request đầu tiên của người dùng không bị chậm |
| RAM | giới hạn container 1,5 GB; đo thực tế khoảng 0,4–0,6 GB khi chỉ có SBERT; có DeBERTa thì nên đặt 2 GB | không để ml-service chiếm hết RAM máy chủ |
| CPU | `OMP_NUM_THREADS` / `MKL_NUM_THREADS` = 2 (`ML_THREADS`) | mặc định torch mở một luồng cho mỗi nhân CPU, rất tốn tài nguyên |
| Bảo mật | header `X-Internal-Token`, không mở ra ngoài qua nginx | chỉ api-service được gọi |
| Truy vết | mỗi kết quả kèm `model_version` (vd `rule-based+all-MiniLM-L6-v2`, `deberta@<thời điểm>+all-MiniLM-L6-v2`) | biết lần chạy nào do mô hình nào tạo ra, so sánh được giữa các phiên bản |
| Mở rộng | không lưu trạng thái | chạy nhiều bản sao sau bộ cân bằng tải khi tải tăng |
| Lưu mô hình | thư mục `data/models` mount vào container; cache Hugging Face trong volume riêng | thay checkpoint chỉ cần khởi động lại, không build lại image; SBERT không phải tải lại |

---

## 4. notification-service (Node.js + TypeScript)

| Công nghệ | Phiên bản | Dùng để | Vì sao chọn |
|---|---|---|---|
| **Node.js** | 22 | môi trường chạy | vòng lặp sự kiện hợp với việc giữ hàng nghìn kết nối WebSocket nhưng ít tính toán |
| **TypeScript** | 7 | ngôn ngữ | có kiểu tĩnh, bắt lỗi hợp đồng sự kiện (tên trường, kiểu dữ liệu) ngay lúc biên dịch |
| **Express** | 5.3 | API thông báo (danh sách, số chưa đọc, đánh dấu đã đọc) | framework HTTP phổ biến nhất của Node, bản 5 tự xử lý lỗi của hàm async |
| **Socket.IO** | 4.8 | đẩy thông báo, tiến độ phân tích theo thời gian thực | tự kết nối lại khi rớt mạng, tự chuyển sang long-polling khi WebSocket bị chặn, có "phòng" (room) để gửi riêng cho từng người dùng |
| **amqplib** | 2.2 | nhận sự kiện từ RabbitMQ | client AMQP chuẩn của Node; hỗ trợ prefetch, nack, dead-letter exchange |
| **pg** | 8.23 | lưu thông báo, sự kiện đã xử lý (schema `notification`) | driver PostgreSQL chuẩn của Node |
| **Nodemailer** | 10.2 | gửi email qua SMTP (Gmail khi chạy thật, Mailpit khi phát triển) | thư viện gửi mail phổ biến nhất của Node, chạy với mọi máy chủ SMTP |
| **jsonwebtoken** | 9.0 | xác thực kết nối Socket.IO bằng JWT do api-service cấp | dùng chung khóa bí mật, nên notification-service không phải gọi ngược api-service |
| **Vitest** | 5.0 | kiểm thử chính sách phân phối, mẫu email 3 ngôn ngữ | nhanh, chạy được TypeScript trực tiếp |
| **tsx** | 4.23 | chạy TypeScript khi phát triển | không cần biên dịch trước |

Cơ chế tin cậy: idempotent theo `event_id` (bảng `processed_events`), thử lại với thời gian chờ tăng dần (tối đa 5 lần),
quá số lần thì chuyển vào hàng đợi lỗi (DLQ).

---

## 5. web-app (Vue 3)

| Công nghệ | Phiên bản | Dùng để | Vì sao chọn |
|---|---|---|---|
| **Vue** (Composition API) | 3.5 | xây giao diện theo component | dễ học, hệ thống phản ứng (reactivity) cập nhật giao diện tự động. Composition API tách logic thành hàm dùng lại được. |
| **Vue Router** | 4.6 | điều hướng trang, chặn trang cần đăng nhập hoặc cần quyền admin | router chính thức của Vue |
| **vue-i18n** | 11.4 | 3 ngôn ngữ: tiếng Việt, tiếng Anh, tiếng Nhật | thư viện đa ngôn ngữ chính thức; một script kiểm tra 3 file dịch có đủ và khớp khóa |
| **socket.io-client** | 4.8 | nhận thông báo, tiến độ realtime | đi cặp với Socket.IO ở notification-service |
| **Vite** | 8.3 | máy chủ phát triển, đóng gói | khởi động gần như tức thì, cập nhật nóng khi sửa mã, build production nhỏ gọn |
| **Fontsource** (Anton, Inter) | 5.3 | phông chữ đóng gói kèm ứng dụng | không phụ thuộc Google Fonts lúc chạy, chạy được cả khi không có Internet; có bộ ký tự tiếng Việt |
| **CSS thuần** + biến thiết kế (`tokens.css`, `ui.css`) | — | hệ thiết kế riêng: nền kem / đen than, điểm nhấn cam | không kéo cả thư viện UI nặng; đổi chế độ sáng / tối chỉ cần đổi bộ biến màu |
| **nginx** | 1.27 | phục vụ file tĩnh, chuyển tiếp `/api` và `/socket.io` | trình duyệt chỉ làm việc với một địa chỉ, nên không cần cấu hình CORS; nhẹ (giới hạn 64 MB) |

Mã nguồn chia 4 lớp giống Clean Architecture: domain (luật thuần như quyền theo vai trò, vòng đời xung đột), infrastructure
(HTTP, socket, lưu trữ trình duyệt), application (phiên đăng nhập, thông báo, chỉ báo mạng), presentation (view,
component).

---

## 6. Dữ liệu và hạ tầng

| Công nghệ | Phiên bản | Dùng để | Vì sao chọn |
|---|---|---|---|
| **PostgreSQL** | 16 (khi dùng Docker) | lưu toàn bộ dữ liệu: 19 bảng của api-service + 2 bảng thông báo | dữ liệu có quan hệ rõ ràng; transaction ACID là bắt buộc cho mẫu outbox. Có ENUM (13 kiểu), jsonb cho dữ liệu linh hoạt, advisory lock cho migration. |
| **Supabase** | — | PostgreSQL được quản lý khi chạy thật | không phải tự vận hành máy chủ database, có sao lưu. Kết nối qua Session pooler (cổng 5432, SSL). Bật Row Level Security để chặn Data API công khai của Supabase. |
| **RabbitMQ** (management) | 3 | hàng đợi sự kiện giữa api-service và notification-service | broker AMQP ổn định. Topic exchange định tuyến theo loại sự kiện, alternate exchange giữ sự kiện chưa ai nhận, dead-letter exchange cho sự kiện lỗi, giao diện quản lý ở cổng 15673. |
| **Mailpit** | — | máy chủ SMTP giả khi phát triển | xem email mời, đặt lại mật khẩu ở http://localhost:8025 mà không gửi ra ngoài |
| **Gmail SMTP** (App Password) | — | gửi email thật | miễn phí, ổn định; App Password không lộ mật khẩu chính của tài khoản |

---

## 7. Đóng gói và triển khai

| Công nghệ | Dùng để | Vì sao |
|---|---|---|
| **Docker** | đóng gói từng dịch vụ | chạy giống nhau trên mọi máy (Windows, Linux) |
| **Multi-stage build** | build ở image đầy đủ, chạy ở image tối giản | image chạy nhỏ, không chứa công cụ build |
| **Docker Compose** | dựng 7 container bằng một lệnh | khai báo cổng, biến môi trường, healthcheck, giới hạn RAM ở một chỗ |
| **`reqsentinel/up.sh`** | script khởi động: chỉ build image còn thiếu, build lần lượt, dừng khi RAM trống dưới 700 MB, `rebuild <service>` để build lại từng phần | `docker compose up --build` build 4 image song song, dễ làm treo máy ít RAM |
| **Giới hạn RAM mỗi container** | ml 1,5 GB, api / notification 256 MB, web 64 MB… | cả hệ thống đo được khoảng 0,8 GB; không container nào chiếm hết máy |

---

## 8. Công cụ phát triển và kiểm thử

| Công cụ | Dùng để |
|---|---|
| Visual Studio Code, Git, GitHub | viết mã, quản lý phiên bản |
| `go test` | 18 kiểm thử luật nghiệp vụ của api-service (domain, bảo mật, Excel) |
| Vitest | 16 kiểm thử của notification-service |
| pytest | kiểm thử pipeline và API của ml-service |
| Chrome DevTools Protocol | kịch bản kiểm thử giao diện tự động và chụp màn hình |
| draw.io | vẽ biểu đồ UML trong báo cáo |

---

## 9. Trả lời nhanh "vì sao chọn …"

| Câu hỏi | Trả lời ngắn |
|---|---|
| Sao không viết hết bằng một ngôn ngữ? | Mỗi phần có kiểu tải khác nhau. Học máy chỉ có hệ sinh thái tốt ở Python; Go hợp với API và job nền; Node hợp với nhiều kết nối WebSocket. |
| Sao Go mà không phải Java / Node cho API? | Một file chạy duy nhất, khởi động nhanh, chỉ cần 256 MB RAM, xử lý đồng thời bằng goroutine dễ hơn thread. |
| Sao không dùng ChatGPT / LLM? | Kết quả phải ổn định để theo dõi xung đột qua nhiều lần chạy, phải giải thích được, và không gửi đặc tả của khách ra ngoài. |
| Sao DeBERTa mà không phải BERT? | Disentangled attention nắm vị trí từ trong câu tốt hơn; cùng cỡ base mà gán nhãn token tốt hơn. |
| Sao MiniLM mà không mô hình lớn hơn? | Cụm cần so rất ngắn; MiniLM nhanh trên CPU và đã được huấn luyện sẵn cho so nghĩa câu ngắn. |
| Sao PostgreSQL mà không MongoDB? | Dữ liệu có quan hệ và mẫu outbox cần transaction ACID; phần linh hoạt đã có jsonb. |
| Sao cần RabbitMQ? | Thông báo, email chậm hay lỗi không được làm chậm thao tác nghiệp vụ; sự kiện không mất khi một bên tạm dừng. |
| Sao Vue mà không React? | Dễ học, cú pháp template gần HTML, có sẵn router và i18n chính thức; đủ cho quy mô hệ thống này. |
