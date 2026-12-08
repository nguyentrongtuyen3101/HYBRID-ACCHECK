"""
Sinh nhãn BIO (token-level) để fine-tune DeBERTa Token Classification.

QUAN TRỌNG:
  - Ground-truth lấy từ NỘI DUNG LITERAL trong user_story (và AC nếu có).
  - KHÔNG lấy từ permission_matrix (PM có thể đã bị mutate ở case conflict).
  - Đây là NHÃN BẠC (sinh bằng luật): người phải rà các bản ghi có `review` trước khi dùng làm dữ liệu vàng.

Nhãn token:
  O, B-ROLE, I-ROLE, B-ACTION, I-ACTION, B-RESOURCE, I-RESOURCE,
  B-SCOPE, I-SCOPE, B-CONDITION, I-CONDITION, B-EFFECT, I-EFFECT

Chạy:
  # dataset 200 mẫu → file huấn luyện
  accheck-ml-labels \\
    --dataset data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json \\
    --output data/processed/bio_token_labels.json

  # thêm: story từ nguồn ngoài (kết quả của prepare_external_stories) → nhãn bạc chờ rà
  accheck-ml-labels --external data/interim/external_stories.json \\
    --external-output data/interim/bio_external_silver.json

Sửa so với bản cũ:
  - Tìm từ khóa phạm vi / phủ định theo RANH GIỚI TỪ (bản cũ dò chuỗi con: "shown" bị gắn SCOPE "own").
  - Tách câu bằng chung bộ phân tích với prepare_external_stories: dấu phẩy sau vai trò không bắt buộc,
    bỏ "be able to", nhận cụm động từ ("look up") và động từ nối tiếp ("edit and delete").
  - Cắt mệnh đề mục đích và mạo từ khỏi tài nguyên (bản cũ kéo tài nguyên tới hết câu).
  - Gắn nhãn CONDITION cho mệnh đề "only if / only when / unless / provided that / as long as".
"""
from __future__ import annotations

import argparse
import json
import re
from pathlib import Path
from typing import Optional

from accheck_ml.training.prepare_external_stories import parse_story

# ---------- Label set ----------
LABELS = [
    "O",
    "B-ROLE",
    "I-ROLE",
    "B-ACTION",
    "I-ACTION",
    "B-RESOURCE",
    "I-RESOURCE",
    "B-SCOPE",
    "I-SCOPE",
    "B-CONDITION",
    "I-CONDITION",
    "B-EFFECT",
    "I-EFFECT",
]

# Câu dạng đơn giản (hay gặp ở AC): "<Role> can/may/shall <action> <resource>"
_SIMPLE = re.compile(
    r"^\W*(?P<role>[\w\s\-]+?)"
    r"\s+(?:(?:may|can|shall|should|must)(?:\s+not)?(?:\s+be\s+able\s+to)?|cannot|"
    r"(?:is|are)\s+(?:not\s+)?(?:able|allowed)\s+to)\s+"
    r"(?P<action>[\w\-]+)"
    r"\s+"
    r"(?P<resource>[\w\s\-]+?)"
    r"(?:,|\.|$)",
    re.IGNORECASE,
)

# Từ khóa — luôn tìm theo ranh giới từ (\b)
_SCOPE_RE = re.compile(r"\b(my\s+own|their\s+own|own|assigned|all|any|every)\b", re.IGNORECASE)
_EFFECT_RE = re.compile(
    r"\b(must\s+not|cannot|can\s+not|should\s+not|may\s+not|(?:is|are|am)\s+not\s+allowed\s+to|not\s+be\s+able\s+to)\b",
    re.IGNORECASE,
)
# Mệnh đề điều kiện: từ từ khóa tới dấu phẩy / "so that" / hết câu
_CONDITION_RE = re.compile(
    r"\b(?:only\s+if|only\s+when|unless|provided\s+that|as\s+long\s+as)\b.*?(?=,|\s+so\s+that\b|\.\s*$|$)",
    re.IGNORECASE,
)
# Bắt đầu mệnh đề mục đích: phần sau không thuộc yêu cầu phân quyền
_PURPOSE_CLAUSE = re.compile(r"(?:,\s*|\s+)(?:so\s+that|so\s+i\b|in\s+order\s+to)\b", re.IGNORECASE)
# Từ phạm vi đứng đầu tài nguyên: "own borrowing history" → tài nguyên "borrowing history"
_SCOPE_PREFIX = re.compile(r"^(?:own|assigned|all|any|every)\s+", re.IGNORECASE)


def simple_tokenize(text: str) -> list[tuple[str, int, int]]:
    """
    Tokenize đơn giản theo whitespace + giữ punctuation tách riêng.
    Trả về list (token, start_char, end_char).
    """
    tokens = []
    for m in re.finditer(r"\S+", text):
        raw = m.group()
        start = m.start()
        core = raw
        trailing = ""
        while core and core[-1] in ".,;:!?\"')":
            trailing = core[-1] + trailing
            core = core[:-1]
        leading = ""
        while core and core[0] in "\"'(":
            leading += core[0]
            core = core[1:]

        pos = start
        if leading:
            tokens.append((leading, pos, pos + len(leading)))
            pos += len(leading)
        if core:
            tokens.append((core, pos, pos + len(core)))
            pos += len(core)
        if trailing:
            tokens.append((trailing, pos, pos + len(trailing)))
    return tokens


def char_span_to_token_labels(
    tokens: list[tuple[str, int, int]],
    spans: list[tuple[int, int, str]],
) -> list[str]:
    """
    spans: list of (start_char, end_char, label_base) e.g. (10, 22, "ROLE")
    Gán B-/I- theo token overlap. Span sau ghi đè span trước nếu chồng nhau.
    """
    labels = ["O"] * len(tokens)
    for start_c, end_c, base in spans:
        first = True
        for i, (_, t_start, t_end) in enumerate(tokens):
            if t_end <= start_c or t_start >= end_c:
                continue
            labels[i] = f"B-{base}" if first else f"I-{base}"
            first = False
    return labels


def find_span_in_text(text: str, phrase: str, start: int = 0) -> Optional[tuple[int, int]]:
    """Tìm phrase (không phân biệt hoa thường, theo ranh giới từ) từ vị trí start; trả (start, end) hoặc None."""
    if not phrase:
        return None
    m = re.compile(rf"(?<!\w){re.escape(phrase)}(?!\w)", re.IGNORECASE).search(text, start)
    return (m.start(), m.end()) if m else None


def extract_spans_from_user_story(text: str) -> list[tuple[int, int, str]]:
    """Trích span Role / Action / Resource / Scope / Condition / Effect từ nguyên văn câu."""
    spans: list[tuple[int, int, str]] = []

    parsed = parse_story(text)
    if parsed["role"]:
        # mẫu Connextra: tìm lần lượt từ trái sang phải để không bắt nhầm chỗ khác trong câu
        pos = 0
        role_raw = re.match(r"^\W*as\s+an?\s+(?P<role>[^,]+?)\s*,?\s+i\s", text, re.IGNORECASE)
        if role_raw:
            spans.append((role_raw.start("role"), role_raw.end("role"), "ROLE"))
            pos = role_raw.end("role")
        for verb in [parsed["action"], *parsed["extra_actions"]]:
            found = find_span_in_text(text, verb, pos)
            if found:
                spans.append((found[0], found[1], "ACTION"))
                pos = found[1]
        resource = _SCOPE_PREFIX.sub("", parsed["resource"])
        found = find_span_in_text(text, resource, pos)
        if found:
            spans.append((found[0], found[1], "RESOURCE"))
    else:
        m = _SIMPLE.search(text)
        if m:
            for group, label in (("role", "ROLE"), ("action", "ACTION"), ("resource", "RESOURCE")):
                spans.append((m.start(group), m.end(group), label))

    # Phạm vi / điều kiện / phủ định chỉ tính trong MỆNH ĐỀ CHÍNH (trước "so that", "in order to"):
    # "…so that I am not limited…" không phải là Deny.
    cut = _PURPOSE_CLAUSE.search(text)
    main = text[: cut.start()] if cut else text
    # Từ phạm vi phải nằm cạnh tài nguyên: từ sau hành động tới hết tài nguyên ("view all orders", "my own history")
    act_end = max((e for _, e, t in spans if t == "ACTION"), default=0)
    res_end = max((e for _, e, t in spans if t == "RESOURCE"), default=len(main))
    m = _SCOPE_RE.search(main, act_end)
    if m and m.start() < res_end:
        spans.append((m.start(), m.end(), "SCOPE"))
    m = _CONDITION_RE.search(main)
    if m:
        spans.append((m.start(), m.end(), "CONDITION"))
    # Phủ định phải đứng TRƯỚC hành động ("I cannot delete", "Guests must not edit"),
    # không tính phủ định trong mệnh đề quan hệ của tài nguyên ("files that cannot be …").
    action_starts = [s for s, _, t in spans if t == "ACTION"]
    m = _EFFECT_RE.search(main)
    if m and (not action_starts or m.start() < min(action_starts)):
        spans.append((m.start(), m.end(), "EFFECT"))
    return spans


def review_flags(spans: list[tuple[int, int, str]], text: str) -> list[str]:
    """Lý do bản ghi cần người rà (rỗng = trông ổn)."""
    kinds = {t for _, _, t in spans}
    flags = [f"thiếu {k}" for k in ("ROLE", "ACTION", "RESOURCE") if k not in kinds]
    for s, e, t in spans:
        if t == "RESOURCE" and len(text[s:e].split()) > 4:
            flags.append("tài nguyên dài hơn 4 từ")
    return flags


def make_record(rid: str, text: str, meta: dict) -> dict:
    tokens_info = simple_tokenize(text)
    spans = extract_spans_from_user_story(text)
    return {
        "id": rid,
        **meta,
        "text": text,
        "tokens": [t[0] for t in tokens_info],
        "labels": char_span_to_token_labels(tokens_info, spans),
        "review": review_flags(spans, text),
        "spans_debug": [{"start": s, "end": e, "type": t, "text": text[s:e]} for s, e, t in spans],
    }


def process_item(item: dict) -> list[dict]:
    """Tạo bản ghi BIO từ 1 mẫu dataset: 1 bản ghi cho story + 1 bản ghi cho mỗi AC."""
    meta = {
        "source_id": item.get("source_id"),
        "origin": item.get("origin", "unknown"),
        "conflict_label": item.get("conflict_label"),
    }
    records = [make_record(item["id"], item["user_story"], meta)]
    for i, ac in enumerate(item.get("acceptance_criteria") or []):
        if ac and ac.strip():
            records.append(make_record(f"{item['id']}_AC{i + 1}", ac, meta))
    return records


def process_external(item: dict) -> dict:
    """Bản ghi BIO từ 1 story nguồn ngoài (kết quả prepare_external_stories)."""
    meta = {
        "source_id": f"{item['source']}#{item['project']}:{item['line']}",
        "origin": item["source"],
        "domain": item["domain"],
    }
    return make_record(item["id"], item["user_story"], meta)


def summarize(records: list[dict]) -> dict:
    stats = {"with_role": 0, "with_action": 0, "with_resource": 0, "empty_spans": 0, "needs_review": 0}
    for rec in records:
        labs = set(rec["labels"])
        stats["with_role"] += any(lab.endswith("ROLE") for lab in labs)
        stats["with_action"] += any(lab.endswith("ACTION") for lab in labs)
        stats["with_resource"] += any(lab.endswith("RESOURCE") for lab in labs)
        stats["empty_spans"] += labs == {"O"} or not labs
        stats["needs_review"] += bool(rec["review"])
    return stats


def write_bio(path: Path, records: list[dict]) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        json.dump({"label_list": LABELS, "num_records": len(records), "records": records}, f,
                  ensure_ascii=False, indent=2)


def main():
    parser = argparse.ArgumentParser(description="Generate BIO labels for DeBERTa fine-tuning")
    parser.add_argument("--dataset", default="data/processed/hybrid_accheck_dataset_ecommerce_cms_200.json")
    parser.add_argument("--output", default="data/processed/bio_token_labels.json")
    parser.add_argument("--external", help="file từ prepare_external_stories (chỉ lấy câu access_relevant)")
    parser.add_argument("--external-output", default="data/interim/bio_external_silver.json")
    args = parser.parse_args()

    if not args.external or Path(args.dataset).exists():
        with open(args.dataset, encoding="utf-8") as f:
            dataset = json.load(f)
        records = [rec for item in dataset for rec in process_item(item)]
        write_bio(Path(args.output), records)
        print(f"Đã ghi {len(records)} records → {args.output}")
        print(f"Stats: {summarize(records)}")

    if args.external:
        with open(args.external, encoding="utf-8") as f:
            external = [it for it in json.load(f) if it.get("access_relevant")]
        ext_records = [process_external(it) for it in external]
        write_bio(Path(args.external_output), ext_records)
        print(f"Đã ghi {len(ext_records)} records (nhãn bạc, chờ rà) → {args.external_output}")
        print(f"Stats: {summarize(ext_records)}")


if __name__ == "__main__":
    main()
