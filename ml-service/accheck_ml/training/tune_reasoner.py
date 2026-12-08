"""
Dò ngưỡng so khớp / suy luận trên tập VAL của bộ gộp (không dùng test để khỏi "học tủ" tập báo cáo).

Trích xuất (DeBERTa/luật) chạy 1 lần rồi lưu lại; mỗi tổ hợp ngưỡng chỉ chạy lại chuẩn hoá → so khớp → suy luận.
Chạy: python -m accheck_ml.training.tune_reasoner [--per-label 150] [--split val]
In bảng top tổ hợp theo Macro-F1 và đánh giá tổ hợp tốt nhất trên các split khác (--report test test_core).
"""
import argparse
import asyncio
import itertools
import json
import random
import sys

from loguru import logger

from accheck_ml.training.evaluate_dataset import ALL_LABELS, compute_prf1, load_dataset, to_payload
from accheck_ml.services.pipeline import HybridACCheckPipeline

GRID = {
    "threshold": [0.45, 0.55],
    "role_min": [0.0, 0.5, 0.6, 0.65, 0.7, 0.75, 0.8],
    "resource_min": [0.0, 0.2, 0.3, 0.4],
    "cond_match": [0.4, 0.6],
    "cond_missing_in_pm": [True, False],
}


def pick(dataset, splits, per_label, seed):
    rows = [x for x in dataset if x.get("split") in splits]
    if not per_label:
        return rows
    rng = random.Random(seed)
    out = []
    for lbl in ALL_LABELS:
        r = [x for x in rows if x["conflict_label"] == lbl]
        rng.shuffle(r)
        out += r[:per_label]
    return out


def apply(pipe, cfg):
    pipe.aligner.threshold = cfg["threshold"]
    pipe.aligner.role_min = cfg["role_min"]
    pipe.aligner.resource_min = cfg["resource_min"]
    pipe.reasoner.cond_match = cfg["cond_match"]
    pipe.reasoner.cond_missing_in_pm = cfg["cond_missing_in_pm"]
    pipe.reasoner.missing_from_ac = cfg.get("missing_from_ac", False)
    pipe.reasoner.scope_all_needs_mention = cfg.get("scope_all_needs_mention", True)


async def score(pipe, rows):
    conf = {a: {b: 0 for b in ALL_LABELS} for a in ALL_LABELS}
    for x in rows:
        res = await pipe.run(to_payload(x))
        pred = res.conflicts[0].conflict_type.value if res.conflicts else "Normal"
        conf[x["conflict_label"]][pred] += 1
    f1 = {l: compute_prf1(conf, l)[2] for l in ALL_LABELS if sum(conf[l].values())}
    n = sum(sum(r.values()) for r in conf.values())
    acc = sum(conf[l][l] for l in ALL_LABELS) / n
    return sum(f1.values()) / len(f1), acc, f1


async def main_async(args):
    logger.remove()
    logger.add(sys.stderr, level="WARNING")
    data = load_dataset(args.dataset)
    tune_rows = pick(data, args.split, args.per_label, args.seed)
    report = {sp: pick(data, [sp], args.report_per_label if sp != "test_core" else None, args.seed) for sp in args.report}
    pipe = HybridACCheckPipeline()
    cache = {}
    orig = pipe._extract_with_fallback

    async def cached(text, source):
        k = (text, source)
        if k not in cache:
            cache[k] = await orig(text, source)
        return cache[k]
    pipe._extract_with_fallback = cached

    keys = list(GRID)
    results = []
    combos = list(itertools.product(*GRID.values()))
    print(f"Dò {len(combos)} tổ hợp trên {len(tune_rows)} mẫu {args.split} (extractor: {pipe.extractor_name})", flush=True)
    for i, vals in enumerate(combos):
        cfg = dict(zip(keys, vals))
        apply(pipe, cfg)
        mf1, acc, f1 = await score(pipe, tune_rows)
        results.append((mf1, acc, cfg, f1))
        if i == 0:
            print(f"  (đã trích xuất {len(cache)} câu)", flush=True)
    results.sort(key=lambda r: -r[0])
    print("\nTop 10 theo Macro-F1 trên", args.split)
    for mf1, acc, cfg, f1 in results[:10]:
        print(f"  macroF1={mf1:.3f} acc={acc*100:.1f}%  {cfg}")
    base_cfg = {"threshold": 0.55, "role_min": 0.0, "resource_min": 0.0, "cond_match": 0.4, "cond_missing_in_pm": False,
                "missing_from_ac": True, "scope_all_needs_mention": False}
    best = results[0][2]
    out = {"tune_split": args.split, "n_tune": len(tune_rows), "best": best, "top": [
        {"macro_f1": r[0], "acc": r[1], **r[2]} for r in results[:10]], "report": {}}
    for name, cfg in (("best", best), ("cũ (ngưỡng mặc định, không chặn vai trò)", base_cfg)):
        apply(pipe, cfg)
        print(f"\n== Cấu hình {name}: {cfg}")
        for sp, rows in report.items():
            mf1, acc, f1 = await score(pipe, rows)
            print(f"  {sp:10} n={len(rows):<4} acc={acc*100:5.1f}%  macroF1={mf1:.3f}  " +
                  " ".join(f"{l.split()[0]}={v:.2f}" for l, v in f1.items()))
            out["report"].setdefault(name, {})[sp] = {"n": len(rows), "acc": acc, "macro_f1": mf1, "f1": f1}
    if args.out:
        with open(args.out, "w", encoding="utf-8") as f:
            json.dump(out, f, ensure_ascii=False, indent=1)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--dataset", default="data/processed/hybrid_accheck_dataset_merged.json")
    ap.add_argument("--split", nargs="*", default=["val"])
    ap.add_argument("--per-label", type=int, default=150)
    ap.add_argument("--report", nargs="*", default=["test", "test_core"])
    ap.add_argument("--report-per-label", type=int, default=150)
    ap.add_argument("--seed", type=int, default=0)
    ap.add_argument("--out", default="data/processed/reasoner_tuning.json")
    asyncio.run(main_async(ap.parse_args()))


if __name__ == "__main__":
    main()
