"""
Tập test GOLD (người rà) cho bước trích xuất — để có con số đánh giá trung thực đưa vào báo cáo.

Nhãn BIO của bộ gộp chủ yếu do luật gán (silver). Chấm mô hình trên nhãn luật thì chỉ đo được "mô hình giống luật
tới đâu". Tập gold là ~400 câu của phần test do người kiểm lại từng thực thể.

Hai bước:
  1. export — chọn câu từ phần test (phân tầng theo loại câu, lĩnh vực, ưu tiên câu có phạm vi/điều kiện/phủ định),
     ghi ra CSV (mở bằng Excel / LibreOffice) đã điền sẵn nhãn hiện tại để người rà chỉ cần sửa ô sai:
        python -m accheck_ml.training.gold_review export --n 400
     → data/interim/gold_review.csv
  2. import — đọc CSV đã rà, chuyển ngược thành BIO:
        python -m accheck_ml.training.gold_review import
     → data/processed/bio_gold_test.json  (quality = "gold-manual", split = "test_gold")
     Bản Claude rà (data/interim/gold_review_claude.csv, ghi chú "claude: …" từng dòng) nhập riêng:
        python -m accheck_ml.training.gold_review import --csv data/interim/gold_review_claude.csv \
               --out data/processed/bio_gold_claude_test.json --quality gold-claude --split test_gold_claude
     Dòng nào ghi cụm không có trong câu sẽ được báo lại để sửa.

Quy ước khi rà (cột trong CSV):
  role / action / resource / scope / condition / effect : chép NGUYÊN VĂN cụm từ trong câu; nhiều cụm cách nhau " | "
     (theo thứ tự xuất hiện). Để trống nếu câu không có.
       role      : ai thực hiện ("nurses", "registered user")      — không lấy mạo từ the/a
       action    : động từ chính ("view", "set up")                — không lấy can/may/want to
       resource  : đối tượng bị tác động ("medical records")       — không lấy own/all (đó là scope)
       scope     : own / my own / their own / assigned / all / any / every
       condition : cả mệnh đề điều kiện kể cả từ dẫn ("only if the patient has given consent")
       effect    : cụm phủ định trước hành động ("must not", "cannot", "are not allowed to")
  status : để trống = đã rà và đúng/đã sửa; "skip" = câu hỏng, bỏ khỏi tập gold
  note   : ghi chú tùy ý
"""
from __future__ import annotations

import argparse
import csv
import json
import random
from collections import Counter, defaultdict
from pathlib import Path

from accheck_ml.training.generate_bio_labels import (
    LABELS,
    char_span_to_token_labels,
    find_span_in_text,
    simple_tokenize,
)

FIELDS = ["role", "action", "resource", "scope", "condition", "effect"]
TYPE_OF = {f: f.upper() for f in FIELDS}
SEP = " | "


def export(args) -> None:
    recs = json.loads(Path(args.bio).read_text(encoding="utf-8"))["records"]
    test = [r for r in recs if r.get("split") == "test" and r.get("quality") in ("silver", "gold-projected")]
    rng = random.Random(args.seed)
    rng.shuffle(test)
    rare = lambda r: any(s["type"] in ("SCOPE", "CONDITION", "EFFECT") for s in r["spans"])  # noqa: E731
    # 1/3 câu có nhãn hiếm, phần còn lại chia đều story / requirement, xoay vòng theo lĩnh vực
    picked, seen = [], set()

    def take(pool, k):
        by_dom = defaultdict(list)
        for r in pool:
            if r["id"] not in seen:
                by_dom[r.get("domain", "general")].append(r)
        doms = sorted(by_dom, key=lambda d: -len(by_dom[d]))
        while k > 0 and any(by_dom.values()):
            for d in doms:
                if k > 0 and by_dom[d]:
                    r = by_dom[d].pop()
                    seen.add(r["id"])
                    picked.append(r)
                    k -= 1

    take([r for r in test if rare(r)], args.n // 3)
    rest = args.n - len(picked)
    take([r for r in test if r.get("kind") == "story"], rest // 2)
    take([r for r in test if r.get("kind") != "story"], args.n - len(picked))

    out = Path(args.csv)
    out.parent.mkdir(parents=True, exist_ok=True)
    with open(out, "w", encoding="utf-8-sig", newline="") as f:  # BOM để Excel đọc đúng tiếng Việt / UTF-8
        w = csv.writer(f)
        w.writerow(["id", "domain", "kind", "sentence", *FIELDS, "status", "note"])
        for r in picked:
            spans = sorted(r["spans"], key=lambda s: s["start"])
            vals = {f: SEP.join(s["text"] for s in spans if s["type"] == TYPE_OF[f]) for f in FIELDS}
            w.writerow([r["id"], r.get("domain", ""), r.get("kind", ""), r["text"], *[vals[f] for f in FIELDS], "", ""])
    print(f"Đã ghi {len(picked)} câu → {out}")
    print("Loại câu:", dict(Counter(r.get("kind") for r in picked)))
    print("Có nhãn hiếm (scope/condition/effect):", sum(rare(r) for r in picked))
    print("Lĩnh vực:", dict(Counter(r.get("domain") for r in picked).most_common()))


def import_(args) -> None:
    recs = {r["id"]: r for r in json.loads(Path(args.bio).read_text(encoding="utf-8"))["records"]}
    out_recs, problems, skipped = [], [], 0
    with open(args.csv, encoding="utf-8-sig", newline="") as f:
        for row in csv.DictReader(f):
            if row.get("status", "").strip().lower() == "skip":
                skipped += 1
                continue
            text = row["sentence"]
            spans = []
            for field in FIELDS:
                pos = 0
                for phrase in [p.strip() for p in (row.get(field) or "").split("|") if p.strip()]:
                    found = find_span_in_text(text, phrase, pos) or find_span_in_text(text, phrase)
                    # cụm trùng chữ với cụm đã gán ("data" trong "Data Publishing User") → tìm lần xuất hiện sau
                    while found and any(found[0] < e and st < found[1] for st, e, _ in spans):
                        found = find_span_in_text(text, phrase, found[1])
                    if not found:
                        problems.append(f"{row['id']}: không thấy {field} '{phrase}' trong câu")
                        continue
                    spans.append((*found, TYPE_OF[field]))
                    pos = found[1]
            spans.sort()
            overlap = [(a, b) for a, b in zip(spans, spans[1:]) if b[0] < a[1]]
            if overlap:
                problems.append(f"{row['id']}: các cụm chồng lên nhau {[(text[a[0]:a[1]], text[b[0]:b[1]]) for a, b in overlap]}")
            toks = simple_tokenize(text)
            src = recs.get(row["id"], {})
            out_recs.append({
                "id": f"GOLDM_{row['id']}", "source_id": src.get("source_id"), "origin": src.get("origin"),
                "kind": row.get("kind"), "domain": row.get("domain"), "license_use": src.get("license_use"),
                "generated": src.get("generated", False), "quality": args.quality, "split": args.split,
                "note": row.get("note", ""), "text": text, "tokens": [t[0] for t in toks],
                "labels": char_span_to_token_labels(toks, spans), "review": [],
                "spans": [{"start": s, "end": e, "type": t, "text": text[s:e]} for s, e, t in spans],
                "changed_vs_auto": sorted((s["start"], s["end"], s["type"]) for s in src.get("spans", [])) != spans,
            })
    Path(args.out).write_text(json.dumps({"label_list": LABELS, "num_records": len(out_recs), "records": out_recs},
                                         ensure_ascii=False, indent=1), encoding="utf-8")
    changed = sum(r["changed_vs_auto"] for r in out_recs)
    print(f"Đã ghi {len(out_recs)} câu gold → {args.out} (bỏ {skipped}); "
          f"{changed} câu đã sửa so với nhãn tự động ({changed / max(1, len(out_recs)):.0%})")
    for p in problems:
        print("  ⚠", p)


def main() -> None:
    ap = argparse.ArgumentParser(description="Xuất / nhập tập test gold do người rà")
    ap.add_argument("mode", choices=["export", "import"])
    ap.add_argument("--bio", default="data/processed/bio_token_labels_merged.json")
    ap.add_argument("--csv", default="data/interim/gold_review.csv")
    ap.add_argument("--out", default="data/processed/bio_gold_test.json")
    ap.add_argument("--n", type=int, default=400)
    ap.add_argument("--quality", default="gold-manual",
                    help="nguồn nhãn: gold-manual (người rà) | gold-claude (Claude rà — không phải người kiểm)")
    ap.add_argument("--split", default="test_gold")
    ap.add_argument("--seed", type=int, default=13)
    args = ap.parse_args()
    export(args) if args.mode == "export" else import_(args)


if __name__ == "__main__":
    main()
