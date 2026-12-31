---
title: ReqSentinel ML
emoji: 🔐
colorFrom: indigo
colorTo: blue
sdk: docker
app_port: 7860
pinned: false
---

ML service của ReqSentinel (HYBRID-ACCHECK): DeBERTa trích thực thể + SBERT + luật suy diễn.
Chỉ dùng nội bộ cho api-service; mọi request phân tích phải có header `X-Internal-Token`
(đặt `INTERNAL_TOKEN` trong Settings → Variables and secrets của Space).
