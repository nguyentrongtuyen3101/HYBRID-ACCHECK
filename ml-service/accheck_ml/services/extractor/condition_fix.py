"""
Hậu xử lý cụm CONDITION do DeBERTa dự đoán, theo quy ước gán nhãn (mục 10.8–10.9 DU-LIEU-HUAN-LUYEN.md).

Lỗi hay gặp của model trên 397 câu đã rà:
  1. cụm dài quá — nuốt cả mục đích: "during business hours for auditing purposes" → cắt trước "for auditing purposes";
  2. cụm cụt — dừng ngay sau từ dẫn: "only if", "During" → kéo tới hết vế (dấu phẩy / chấm);
  3. thiếu từ dẫn — "provided they have | received consent" → kéo sang trái lấy "provided they have";

Đã thử và BỎ 2 luật vì làm tụt pipeline trên val/test: (a) bỏ điều kiện ở vế hệ thống ("…, but the session will
expire after 25 minutes") — PM của mẫu silver dựng từ nhãn cũ vẫn chứa điều kiện đó; (b) tự thêm cụm "without …" khi
model không ra CONDITION — bắt nhầm "without changing page", "without talent" → Condition Conflict giả.

Không phụ thuộc torch; span là (start, end, type) theo vị trí ký tự.
"""
from __future__ import annotations

import re

Span = tuple[int, int, str]

_CUE = r"(?:only\s+)?(?:if|when(?:ever)?|unless|provided(?:\s+that)?|providing(?:\s+that)?|as\s+long\s+as|given\s+that|" \
       r"once|while|during|within|before|after|until|outside(?:\s+of)?|between|in\s+case(?:\s+of)?)"
# Từ dẫn đứng ngay trước cụm (có thể kèm chủ ngữ/trợ động từ): "provided they have", "only if the user has"
_LEFT_CUE = re.compile(_CUE + r"(?:\s+(?:that|they|he|she|it|we|you|i|the\s+\w+|users?|has|have|had|is|are|been)){0,3}\s*$",
                       re.IGNORECASE)
# Cụm chỉ gồm từ dẫn (+ đại từ): model dừng quá sớm
_ONLY_CUE = re.compile(r"^" + _CUE + r"(?:\s+(?:the|they|he|she|it|we|you|i|a|an))?$", re.IGNORECASE)
_TIME_START = re.compile(r"^(?:only\s+)?(?:if\s+)?(?:during|within|outside|between|after|before|at|on|in)\b", re.IGNORECASE)
# Cắt đuôi mục đích (mọi cụm) / thêm "for…", "to…", "if…" với cụm thời gian–nơi chốn
_PURPOSE_TAIL = re.compile(r"\s*(?:,\s*)?(?:\bso\s+that\b|\bin\s+order\s+to\b|\bto\s+(?:not|ensure|prevent|avoid|prove|meet|"
                           r"allow|make|keep|maintain|facilitate|support)\b|\bfor\s+(?:the\s+)?(?:\w+\s+){0,2}purposes?\b|"
                           r"\s[.;]\s|[.;]$)", re.IGNORECASE)
_TIME_TAIL = re.compile(r"\s+(?:for|to|if|so|and\s+(?:the|to))\b|\s*,", re.IGNORECASE)
_CLAUSE_END = re.compile(r"\s*[,.;]|\s+(?:and|but)\s+(?:the\s+)?(?:system|session|app|application)\b|$", re.IGNORECASE)
_MAX_WORDS = 18


def _overlaps(a: int, b: int, spans: list[Span], skip: Span | None = None) -> bool:
    return any(s != skip and s[0] < b and a < s[1] for s in spans)


def fix_conditions(text: str, spans: list[Span]) -> list[Span]:
    spans = sorted(spans)
    out: list[Span] = []
    for sp in spans:
        if sp[2] != "CONDITION":
            out.append(sp)
            continue
        s, e, _ = sp
        # 3. kéo sang trái lấy từ dẫn
        m = _LEFT_CUE.search(text[max(0, s - 60):s])
        if m and m.group().strip():
            ns = max(0, s - 60) + m.start()
            if not _overlaps(ns, s, spans, sp):
                s = ns
        # 2. cụm chỉ có từ dẫn → kéo tới hết vế
        if _ONLY_CUE.match(text[s:e].strip()):
            m = _CLAUSE_END.search(text, e)
            ne = m.start() if m else len(text)
            if ne > e and len(text[s:ne].split()) <= _MAX_WORDS and not _overlaps(e, ne, spans, sp):
                e = ne
        # 1. cắt đuôi mục đích
        body = text[s:e]
        m = _PURPOSE_TAIL.search(body, 1)
        if m:
            e = s + m.start()
        if _TIME_START.match(text[s:e]):
            first = re.match(r"\S+(?:\s+(?:if|during|within|outside|between|after|before))?", text[s:e])
            m = _TIME_TAIL.search(text[s:e], first.end() if first else 1)
            if m:
                e = s + m.start()
        e = s + len(text[s:e].rstrip(" ,.;:"))
        if e > s:
            out.append((s, e, "CONDITION"))
    return sorted(out)
