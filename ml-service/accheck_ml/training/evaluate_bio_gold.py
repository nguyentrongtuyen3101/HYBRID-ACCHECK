"""
Chấm DeBERTa (F1 thực thể, khớp đúng ranh giới) trên tập BIO đã rà lại, so với nhãn tự động cũ của cùng các câu.

    python -m accheck_ml.training.evaluate_bio_gold --gold data/processed/bio_gold_claude_test.json

Không cần seqeval: tự tách span từ nhãn BIO theo từ (word-level, lấy nhãn subword đầu tiên của mỗi từ).
"""
from __future__ import annotations

import argparse
import json
from collections import Counter
from pathlib import Path

TYPES = ["ROLE", "ACTION", "RESOURCE", "SCOPE", "CONDITION", "EFFECT"]


def spans_of(labels: list[str]) -> set[tuple[int, int, str]]:
    out, start, typ = set(), None, None
    for i, lab in enumerate(labels + ["O"]):
        if typ and not (lab == f"I-{typ}"):
            out.add((start, i, typ))
            typ = None
        if lab.startswith("B-") or (lab.startswith("I-") and typ is None):
            start, typ = i, lab[2:]
    return out


def score(gold: list[list[str]], pred: list[list[str]]) -> dict:
    tp, fp, fn = Counter(), Counter(), Counter()
    for g, p in zip(gold, pred):
        gs, ps = spans_of(g), spans_of(p)
        for s in ps & gs:
            tp[s[2]] += 1
        for s in ps - gs:
            fp[s[2]] += 1
        for s in gs - ps:
            fn[s[2]] += 1

    def f1(t, a, b):
        pr = t / (t + a) if t + a else 0.0
        rc = t / (t + b) if t + b else 0.0
        return 2 * pr * rc / (pr + rc) if pr + rc else 0.0
    res = {t: (round(f1(tp[t], fp[t], fn[t]), 3), tp[t] + fn[t]) for t in TYPES}
    res["micro"] = (round(f1(sum(tp.values()), sum(fp.values()), sum(fn.values())), 3), sum(tp.values()) + sum(fn.values()))
    return res


def score_overlap(gold: list[list[str]], pred: list[list[str]]) -> dict:
    """Khớp lỏng: span dự đoán đúng loại và chồng lấn ≥ 1 từ với span chuẩn → tách lỗi ranh giới khỏi lỗi bỏ sót."""
    hit_p, n_p, hit_g, n_g = Counter(), Counter(), Counter(), Counter()
    for g, p in zip(gold, pred):
        gs, ps = spans_of(g), spans_of(p)
        for a in ps:
            n_p[a[2]] += 1
            hit_p[a[2]] += any(b[2] == a[2] and a[0] < b[1] and b[0] < a[1] for b in gs)
        for b in gs:
            n_g[b[2]] += 1
            hit_g[b[2]] += any(a[2] == b[2] and a[0] < b[1] and b[0] < a[1] for a in ps)

    def f1(t):
        pr = hit_p[t] / n_p[t] if n_p[t] else 0.0
        rc = hit_g[t] / n_g[t] if n_g[t] else 0.0
        return round(2 * pr * rc / (pr + rc), 3) if pr + rc else 0.0
    return {t: f1(t) for t in TYPES}


def predict(model_dir: str, token_lists: list[list[str]]) -> list[list[str]]:
    import torch
    from transformers import AutoModelForTokenClassification, AutoTokenizer
    tok = AutoTokenizer.from_pretrained(model_dir)
    model = AutoModelForTokenClassification.from_pretrained(model_dir).eval()
    id2label = {int(k): v for k, v in json.loads((Path(model_dir) / "label_maps.json").read_text())["id2label"].items()}
    out = []
    for words in token_lists:
        enc = tok(words, is_split_into_words=True, return_tensors="pt", truncation=True, max_length=128)
        with torch.no_grad():
            ids = model(**enc).logits.argmax(-1)[0].tolist()
        labs, seen = ["O"] * len(words), set()
        for pos, w in enumerate(enc.word_ids()):
            if w is not None and w not in seen:
                seen.add(w)
                labs[w] = id2label[ids[pos]]
        out.append(labs)
    return out


def postprocess(words: list[str], labels: list[str]) -> list[str]:
    """Áp hậu xử lý CONDITION của extractor (condition_fix) lên nhãn theo từ: nối từ bằng dấu cách → span ký tự → lại nhãn."""
    from accheck_ml.services.extractor.condition_fix import fix_conditions
    from accheck_ml.services.extractor.entity_grouping import merge_adjacent_resources
    from accheck_ml.training.normalize_spans import split_verb_in_resource
    starts, pos = [], 0
    for w in words:
        starts.append(pos)
        pos += len(w) + 1
    text = " ".join(words)
    char = [(starts[a], starts[b - 1] + len(words[b - 1]), t) for a, b, t in spans_of(labels)]
    out = ["O"] * len(words)
    for cs, ce, t in fix_conditions(text, merge_adjacent_resources(text, split_verb_in_resource(text, char))):
        idx = [i for i, st in enumerate(starts) if st >= cs and st + len(words[i]) <= ce]
        for k, i in enumerate(idx):
            out[i] = ("B-" if k == 0 else "I-") + t
    return out


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--gold", default="data/processed/bio_gold_claude_test.json")
    ap.add_argument("--auto", default="data/processed/bio_token_labels_merged.json", help="nhãn tự động cũ (cùng id)")
    ap.add_argument("--model", default="data/models/deberta-extractor")
    ap.add_argument("--post", action="store_true", help="áp hậu xử lý CONDITION như extractor khi chạy thật")
    args = ap.parse_args()

    gold = json.loads(Path(args.gold).read_text(encoding="utf-8"))["records"]
    auto = {r["id"]: r for r in json.loads(Path(args.auto).read_text(encoding="utf-8"))["records"]}
    pairs = [(g, auto.get(g["id"].split("_", 1)[1])) for g in gold]
    pairs = [(g, a) for g, a in pairs if a and a["tokens"] == g["tokens"]]
    print(f"{len(pairs)}/{len(gold)} câu có nhãn tự động cùng cách tách từ")
    pred = predict(args.model, [g["tokens"] for g, _ in pairs])
    if args.post:
        pred = [postprocess(g["tokens"], p) for (g, _), p in zip(pairs, pred)]

    groups = {"tất cả": lambda g: True, "requirement": lambda g: g.get("kind") == "requirement",
              "story": lambda g: g.get("kind") == "story"}
    hdr = f"{'':28} {'micro':>7} " + " ".join(f"{t[:9]:>10}" for t in TYPES)
    print(hdr)
    for name, keep in groups.items():
        idx = [i for i, (g, _) in enumerate(pairs) if keep(g)]
        for ref_name, ref in (("nhãn đã rà", lambda i: pairs[i][0]["labels"]), ("nhãn tự động cũ", lambda i: pairs[i][1]["labels"])):
            r = score([ref(i) for i in idx], [pred[i] for i in idx])
            print(f"{name + ' / ' + ref_name:28} {r['micro'][0]:7.3f} " +
                  " ".join(f"{r[t][0]:6.3f}({r[t][1]:>3})" for t in TYPES))
    ro = score_overlap([g["labels"] for g, _ in pairs], pred)
    print("tất cả / nhãn đã rà, khớp lỏng (chồng lấn): " + " ".join(f"{t}={ro[t]:.3f}" for t in TYPES))
    r = score([g["labels"] for g, _ in pairs], [a["labels"] for _, a in pairs])
    print(f"\nĐộ khớp nhãn tự động cũ với nhãn đã rà (F1, coi nhãn đã rà là chuẩn): micro {r['micro'][0]:.3f}  " +
          " ".join(f"{t}={r[t][0]:.3f}" for t in TYPES))


if __name__ == "__main__":
    main()
