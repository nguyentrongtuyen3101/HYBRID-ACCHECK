"""
Chuẩn hóa ranh giới span BIO theo quy ước gán nhãn của đề tài (xem docstring gold_review.py).

Nhãn tự động (luật, chiếu nhãn tác giả) cắt cụm không thống nhất: điều kiện lúc có từ dẫn lúc không, tài nguyên dính
đuôi, chuỗi liệt kê hành động ("add, edit, and delete domains") chỉ nhận hành động đầu và gán phần còn lại vào tài
nguyên. Model học theo đó → cắt cụm lệch quy ước (mục 10.8 DU-LIEU-HUAN-LUYEN.md).

Các luật dưới đây viết theo ngữ pháp chung (từ dẫn mệnh đề điều kiện, từ loại đóng ở cuối cụm danh từ, chuỗi động từ
nối bằng dấu phẩy/and/or), KHÔNG rút từ các câu của tập test. Hàm idempotent: chạy lại không đổi kết quả.
"""
from __future__ import annotations

import re

from accheck_ml.training.prepare_external_stories import PERMISSION_VERBS

_EXTRA_VERBS = {
    "add", "approve", "archive", "assign", "attach", "book", "cancel", "comment", "copy", "create", "deactivate",
    "define", "delete", "deploy", "edit", "enter", "erase", "generate", "grant", "hide", "import", "insert", "install",
    "lock", "post", "publish", "print", "propose", "rate", "record", "register", "reject", "remove", "request",
    "restore", "restrict", "review", "save", "schedule", "select", "send", "share", "sort", "store", "submit", "track",
    "transfer", "uninstall", "unlock", "upload", "use", "validate", "verify", "view", "write", "aggregate", "alter",
    "classify", "monitor", "process", "reply", "resolve", "track",
}
VERBS = {v.lower() for v in PERMISSION_VERBS} | _EXTRA_VERBS

# từ dẫn mệnh đề điều kiện (thuộc span CONDITION theo quy ước "cả mệnh đề kể cả từ dẫn")
_COND_CUE = re.compile(
    r"(?:\b(?:provided|providing)(?:\s+that)?|\bon\s+the\s+condition(?:\s+that)?|\bunder\s+the\s+condition(?:\s+that)?"
    r"|\bgiven\s+that|\bcontingent\s+(?:up)?on|\bas\s+long\s+as|\bin\s+case(?:\s+of)?|\bexcept(?:\s+(?:when|if))?"
    r"|\bonly\s+if|\bonly\s+when|\bif|\bwhen(?:ever)?|\bwhile|\bduring|\bbefore|\bafter|\buntil|\bunless|\bonce"
    r"|\bwithin|\boutside(?:\s+of)?|\bwithout)\s+(?:(?:the|a|an)\s+)?$",
    re.IGNORECASE)
_ONLY_BEFORE = re.compile(r"\bonly\s+$", re.IGNORECASE)

# tài nguyên: cắt tại mệnh đề phụ / ngoặc / từ nối vế
_RES_CUT = re.compile(r"\s+(?:but|while|whereas|even|which|that|who|whose|so|because|although|unless)\b|\s+\(|;",
                      re.IGNORECASE)
_LEAD_DET = {"the", "a", "an", "this", "these", "those"}
# từ loại đóng (giới từ, liên từ, phó từ) không thể đứng cuối cụm danh từ
_TRAIL_CLOSED = {
    "only", "even", "directly", "online", "as", "in", "on", "at", "to", "for", "of", "with", "by", "from", "up", "down",
    "out", "also", "too", "again", "later", "manually", "easily", "quickly", "automatically", "now", "here", "there",
    "and", "or", "but", "not", "nor", "into", "onto", "about", "via", "through", "across", "within",
}
_ROLE_TRAIL = {"probably", "therefore", "also", "then", "now", "only", "always", "generally", "usually", "still"}
_SEP_VERB = re.compile(r"(\s*,\s*(?:and\s+|or\s+)?|\s+(?:and|or)\s+)([A-Za-z]+)")


def _words(text: str, s: int, e: int) -> list[tuple[int, int]]:
    return [(m.start(), m.end()) for m in re.finditer(r"\S+", text[s:e])]


def _trim_resource(text: str, s: int, e: int) -> tuple[int, int]:
    if (m := _RES_CUT.search(text, s, e)) and m.start() > s:
        e = m.start()
    while True:
        ws = [(s + a, s + b) for a, b in _words(text, s, e)]
        if len(ws) <= 1:
            return s, e
        first, last = text[ws[0][0]:ws[0][1]].lower(), text[ws[-1][0]:ws[-1][1]].lower().strip(",.;:")
        if first in _LEAD_DET:
            s = ws[1][0]
        elif last in _TRAIL_CLOSED or (last.endswith("ed") and len(last) > 4):
            e = len(text[:ws[-2][1]].rstrip(" ,"))  # bỏ từ cuối
        else:
            return s, e


def normalize_spans(text: str, spans: list[tuple[int, int, str]]) -> list[tuple[int, int, str]]:
    spans = sorted(set(spans))
    # 1. chuỗi liệt kê hành động: ACTION + (", V" | " and V" | ", and V")* → mỗi V là 1 ACTION
    new_actions = []
    for s, e, t in spans:
        if t != "ACTION":
            continue
        pos = e
        while (m := _SEP_VERB.match(text, pos)) and m.group(2).lower() in VERBS:
            new_actions.append((m.start(2), m.end(2), "ACTION"))
            pos = m.end(2)
    if new_actions:
        out = []
        for s, e, t in spans:
            hits = [a for a in new_actions if a[0] < e and s < a[1]]
            if t == "ACTION" or not hits:
                out.append((s, e, t))
                continue
            if t == "RESOURCE":  # "edit and delete domains" bị gán RESOURCE → lấy phần sau động từ cuối
                ns = max(a[1] for a in hits)
                m = re.match(r"[\s,]*(?:(?:and|or)\s+)?", text[ns:e])
                ns += m.end() if m else 0
                if ns < e:
                    out.append((ns, e, t))
            # loại khác chồng lên động từ → bỏ (động từ ưu tiên)
        last = max(a[1] for a in new_actions)
        if not any(t == "RESOURCE" and s >= last for s, e, t in out):
            # tài nguyên cũ chỉ là động từ → lấy cụm danh từ ngay sau động từ cuối (dừng ở từ loại đóng / dấu câu)
            ws = []
            for m in re.finditer(r"[\w'’-]+|[^\w\s]", text[last:]):
                w = m.group().lower()
                if not w[0].isalnum() or w in _TRAIL_CLOSED or w in {"so", "that", "which", "when", "if"} or len(ws) == 5:
                    break
                ws.append((last + m.start(), last + m.end()))
            while ws and text[ws[0][0]:ws[0][1]].lower() in _LEAD_DET:
                ws.pop(0)
            if ws and not any(t == "RESOURCE" for s, e, t in out if s < ws[-1][1] and ws[0][0] < e):
                out.append((ws[0][0], ws[-1][1], "RESOURCE"))
        spans = sorted(set(out) | set(new_actions))
    # 2. CONDITION nới sang trái để lấy từ dẫn (+ "only" đứng ngay trước)
    # 3. RESOURCE cắt đuôi / mạo từ đầu; ROLE bỏ phó từ cuối
    taken = [(s, e) for s, e, t in spans if t != "CONDITION"]
    out = []
    for s, e, t in spans:
        if t == "CONDITION":
            if m := _COND_CUE.search(text, 0, s):
                ns = m.start()
                if not any(a < s and ns < b for a, b in taken):  # không lấn vào span khác
                    s = ns
            if m := _ONLY_BEFORE.search(text, 0, s):
                if not any(a < s and m.start() < b for a, b in taken):
                    s = m.start()
        elif t == "RESOURCE":
            s, e = _trim_resource(text, s, e)
        elif t == "ROLE":
            ws = [(s + a, s + b) for a, b in _words(text, s, e)]
            while len(ws) > 1 and text[ws[-1][0]:ws[-1][1]].lower() in _ROLE_TRAIL:
                ws.pop()
                e = ws[-1][1]
        if e > s:
            out.append((s, e, t))
    # 4. RESOURCE nuốt vế động từ thứ hai ("data and modify the schema") → tách thành ACTION + RESOURCE riêng
    return split_verb_in_resource(text, sorted(set(out)))


_COORD_VERBS = VERBS | {"understand", "configure", "download", "manage", "check", "search", "read", "see", "modify",
                        "update", "change", "access", "export", "change", "maintain", "analyze", "analyse", "compile"}
_COORD_VERB = re.compile(r"(\s*,\s*(?:and\s+|or\s+)?|\s+(?:and|or)\s+)([A-Za-z]+)\s+(?=\S)")


def split_verb_in_resource(text: str, spans: list[tuple[int, int, str]]) -> list[tuple[int, int, str]]:
    """RESOURCE nuốt cả vế động từ thứ hai: "access controls and understand contractual obligations" →
    RESOURCE "access controls" + ACTION "understand" + RESOURCE "contractual obligations". Dùng cho cả nhãn train
    (bước 4 của normalize_spans) và hậu xử lý output của model (DeBERTaExtractor)."""
    out = []
    for s, e, t in sorted(set(spans)):
        if t != "RESOURCE":
            out.append((s, e, t))
            continue
        cur = s
        for m in _COORD_VERB.finditer(text, s, e):
            if m.group(2).lower() not in _COORD_VERBS or m.end() >= e or m.start() <= cur:
                continue
            a, b = _trim_resource(text, cur, m.start())
            if b > a:
                out.append((a, b, "RESOURCE"))
            out.append((m.start(2), m.end(2), "ACTION"))
            cur = m.end()
        a, b = _trim_resource(text, cur, e) if cur > s else (s, e)
        if b > a:
            out.append((a, b, "RESOURCE"))
    return sorted(set(out))
