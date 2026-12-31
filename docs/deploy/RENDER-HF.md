# Deploy miễn phí: Render + Hugging Face Space + CloudAMQP

Sơ đồ khi chạy trên mạng:

```
Vercel (web-app)  ──HTTPS──>  Render: reqsentinel-api  ──HTTPS──>  HF Space: ML (DeBERTa + SBERT)
        │                          │  └──AMQPS──> CloudAMQP (RabbitMQ) ──> Render: reqsentinel-notification
        └──HTTPS + socket────────────────────────────────────────────────────┘          │
                                   Supabase Postgres (dùng chung cho api + notification) ─┘
                                                                     Gmail API (gửi mail) <┘
```

| Thành phần | Nơi chạy | Gói | Giới hạn cần biết |
|---|---|---|---|
| web-app | Vercel | Hobby | đã có |
| api-service | Render | Free (512 MB, 0,1 CPU) | 15 phút không có request thì ngủ, request đầu chờ ~1 phút |
| notification-service | Render | Free | ngủ như trên; lúc ngủ không đọc hàng đợi, mail/thông báo tới trễ |
| ml-service | Hugging Face Space (Docker) | CPU Basic (2 vCPU, 16 GB) | 48 giờ không ai gọi thì ngủ; dậy mất vài phút |
| RabbitMQ | CloudAMQP | Little Lemur | 1 triệu message/tháng, 20 kết nối |
| Database | Supabase | Free | đã có |
| Gửi mail | Gmail API | Free | ~500 mail/ngày; Render free chặn cổng SMTP nên phải gửi qua HTTPS |

Render cho 750 giờ free mỗi tháng trên một workspace; hai service ngủ khi rảnh thì thường đủ.

## 1. RabbitMQ – CloudAMQP

1. Đăng ký <https://www.cloudamqp.com>, **Create New Instance** → plan **Little Lemur (Free)**, region gần Singapore.
2. Mở instance → copy **AMQP URL** (dạng `amqps://user:pass@xxx.rmq.cloudamqp.com/vhost`). Đây là `RABBITMQ_URL`.

## 2. Gửi mail – Gmail API

Render free chặn cổng SMTP 25/465/587, nên notification gửi mail qua Gmail API (HTTPS, cổng 443) bằng chính tài
khoản Gmail gửi đi (vd reqsentinel@gmail.com), quyền `gmail.send`. Không cần số điện thoại hay tên miền riêng.

1. Google Cloud, project dùng cho đăng nhập Google: **APIs & Services → Library → Gmail API → Enable**.
2. **Google Auth Platform → Clients →** client web → **Authorized redirect URIs** thêm `http://127.0.0.1:8765/gmail-callback`.
3. Trên máy (client lấy từ `GOOGLE_CLIENT_ID/SECRET` trong `reqsentinel/.env`):
   `node notification-service/scripts/gmail-token.mjs` → mở link, chọn đúng tài khoản gửi, *Advanced → Go to … (unsafe)*
   (app chưa xác minh với Google), tick quyền gửi mail, *Continue*. Script ghi `GMAIL_CLIENT_ID`, `GMAIL_CLIENT_SECRET`,
   `GMAIL_REFRESH_TOKEN` vào `deploy/secrets/render-notification.env` (không in ra màn hình).
4. Thử gửi: `cd notification-service && npx tsx --env-file=../deploy/secrets/render-notification.env src/tools/send-test-email.ts <email>`.
5. `MAIL_FROM` = `ReqSentinel <tai-khoan-gmail-vua-cap-quyen>`.

Cách khác (cần xác minh số điện thoại ở Brevo): `BREVO_API_KEY`, hoặc SMTP relay Brevo cổng 2525 (`SMTP_USER`, `SMTP_PASSWORD`).

## 3. ML – Hugging Face Space

1. Đăng ký <https://huggingface.co>. Vào **Settings → Access Tokens** tạo 2 token:
   - một token **Write** (để upload),
   - một token **Read** (api-service dùng để gọi Space private, là `ML_SERVICE_BEARER`).
2. Trên máy (đã có checkpoint ở `ml-service/data/models/deberta-extractor`):
   ```bash
   read -rs HF_TOKEN && export HF_TOKEN   # dán token Write (không hiện ra màn hình)
   deploy/hf-space/build.sh <user>/reqsentinel-ml
   ```
   Máy không có lệnh `hf` thì script tự chạy `hf` trong container `python:3.12-slim`; không cần cài gì thêm.
   Script chỉ đẩy code `accheck_ml`, đúng 1 checkpoint DeBERTa (~710 MB) và cache SBERT; Space để **private**.
3. Trên trang Space → **Settings → Variables and secrets → New secret**: `INTERNAL_TOKEN` = một chuỗi ngẫu nhiên
   (`openssl rand -hex 24`). Chuỗi này cũng là `ML_SERVICE_TOKEN` bên api.
4. Đợi Space build xong (tab **Logs**). Địa chỉ gọi: `https://<user>-reqsentinel-ml.hf.space`. Đây là `ML_SERVICE_URL`.
   Kiểm tra: `curl -H "Authorization: Bearer <token-read>" https://<user>-reqsentinel-ml.hf.space/health`.

Nếu Space báo hết quota / yêu cầu trả phí (một số tài khoản free bị chặn từ 2026): dừng ở đây, chuyển sang
phương án nén model int8 để chạy trên Render 512 MB, hoặc Google Cloud Run (cần gắn thẻ).

## 4. api + notification – Render

1. Đăng ký <https://render.com> bằng GitHub, cho phép truy cập repo `HYBRID-ACCHECK`.
2. **New → Blueprint** → chọn repo. Render đọc `render.yaml` ở gốc repo và tạo 2 service + nhóm biến
   `reqsentinel-shared` (tự sinh `JWT_SECRET`).
3. Render hỏi các biến `sync: false`. Dán:

   | Biến | Service | Giá trị |
   |---|---|---|
   | `DATABASE_URL` | cả hai | chuỗi Supabase đang dùng trong `.env` |
   | `RABBITMQ_URL` | cả hai | URL CloudAMQP (bước 1) |
   | `ML_SERVICE_URL` | api | `https://<user>-reqsentinel-ml.hf.space` |
   | `ML_SERVICE_TOKEN` | api | trùng `INTERNAL_TOKEN` của Space |
   | `ML_SERVICE_BEARER` | api | token Read của Hugging Face |
   | `ADMIN_EMAIL`, `ADMIN_PASSWORD` | api | tài khoản quản trị |
   | `GOOGLE_*`, `JIRA_*` | api | như `.env` hiện tại; bỏ trống = tắt tính năng |
   | `GMAIL_CLIENT_ID`, `GMAIL_CLIENT_SECRET`, `GMAIL_REFRESH_TOKEN`, `MAIL_FROM` | notification | bước 2 |

   Callback Google/Jira vẫn trỏ về web (`https://reqsentinel.vercel.app/...`) nên **không cần sửa** trong Google Cloud / Atlassian.
4. Đợi build xong, kiểm tra `https://reqsentinel-api.onrender.com/api/v1/health` và
   `https://reqsentinel-notification.onrender.com/health`.

Sau này mỗi lần `git push` lên `master`, Render tự build lại service có file thay đổi.

## 5. web-app – Vercel

Vercel → project `reqsentinel` → **Settings → Environment Variables** (Production):

```
VITE_API_BASE=https://reqsentinel-api.onrender.com/api/v1
VITE_NOTIFY_API_BASE=https://reqsentinel-notification.onrender.com/api
VITE_NOTIFY_URL=https://reqsentinel-notification.onrender.com
```

Rồi **Deployments → Redeploy** (biến `VITE_*` được nhúng lúc build).

## 6. Sau khi chạy được

- Tắt api + notification chạy local (`docker compose stop api notification` trong `reqsentinel/`) nếu vẫn trỏ cùng
  Supabase, để không có hai nơi cùng xử lý outbox và đồng bộ Jira.
- `JWT_SECRET` trên Render khác bản local nên mọi người phải đăng nhập lại một lần.
- Lần đầu mở web sau một lúc không dùng sẽ chậm ~1 phút (Render dậy); lần phân tích đầu sau 2 ngày không dùng
  có thể chậm vài phút (Space dậy). Phân tích bị lỗi "Analysis service is unavailable" thì đợi rồi thử lại.
